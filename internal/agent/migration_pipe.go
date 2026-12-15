package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The capture pipeline. The tar stream is cut into blocks that are
// compressed in parallel, each as a zstd frame of its own; the frames go in
// order into upload chunks of agentproto.TransferChunk bytes, and one chunk
// is posted while the next fills. Concatenated zstd frames are one valid
// zstd stream, so the restore (and an older agent) reads it as before.

const (
	// migBlockSize is the tar input of one zstd frame. Larger blocks compress
	// a little better; 4 MiB loses well under 1% against one long frame.
	migBlockSize = 4 << 20
	// migCopyBuf is the buffer for file reads and writes: fewer, larger
	// system calls than io.Copy's 32 KiB.
	migCopyBuf = 1 << 20
)

// migWorkers is how many blocks are compressed at the same time. One core
// stays free for the user (the capture runs while they work) and for the
// tar writer and the upload.
func migWorkers() int { return max(1, min(runtime.NumCPU()-1, 4)) }

// frameJob is one block on its way through the compressors.
type frameJob struct {
	in, out []byte
	done    chan struct{}
}

// parallelZstd compresses what is written to it in independent frames,
// several at a time, and writes the frames in order to w.
type parallelZstd struct {
	enc   *zstd.Encoder
	w     io.Writer
	cur   *frameJob      // the block being filled
	order chan *frameJob // jobs in stream order; its capacity bounds the work in flight
	free  chan *frameJob
	done  chan struct{}
	err   atomic.Pointer[error] // first error of w
}

func newParallelZstd(w io.Writer, workers int) (*parallelZstd, error) {
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(workers))
	if err != nil {
		return nil, err
	}
	z := &parallelZstd{enc: enc, w: w, order: make(chan *frameJob, workers), free: make(chan *frameJob, workers+1),
		done: make(chan struct{})}
	go z.writer()
	return z, nil
}

func (z *parallelZstd) failed() error {
	if p := z.err.Load(); p != nil {
		return *p
	}
	return nil
}

// writer writes the frames in order. After an error it only drains, so the
// producer never blocks.
func (z *parallelZstd) writer() {
	defer close(z.done)
	for j := range z.order {
		<-j.done
		if z.failed() == nil {
			if _, err := z.w.Write(j.out); err != nil {
				z.err.CompareAndSwap(nil, &err)
			}
		}
		select {
		case z.free <- j:
		default:
		}
	}
}

func (z *parallelZstd) job() *frameJob {
	select {
	case j := <-z.free:
		j.in, j.out = j.in[:0], j.out[:0]
		return j
	default:
		return &frameJob{in: make([]byte, 0, migBlockSize)}
	}
}

func (z *parallelZstd) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		if err := z.failed(); err != nil {
			return n, err
		}
		if z.cur == nil {
			z.cur = z.job()
		}
		in := z.cur.in
		c := copy(in[len(in):migBlockSize], p)
		z.cur.in = in[:len(in)+c]
		p, n = p[c:], n+c
		if len(z.cur.in) == migBlockSize {
			z.flush()
		}
	}
	return n, nil
}

// flush hands the current block to a compressor.
func (z *parallelZstd) flush() {
	j := z.cur
	if j == nil || len(j.in) == 0 {
		return
	}
	z.cur = nil
	j.done = make(chan struct{})
	z.order <- j // waits while all workers are busy
	go func() {
		j.out = z.enc.EncodeAll(j.in, j.out)
		close(j.done)
	}()
}

// Close compresses what is left and waits until every frame is written.
func (z *parallelZstd) Close() error {
	z.flush()
	close(z.order)
	<-z.done
	_ = z.enc.Close()
	return z.failed()
}

// migUploader cuts the stream into chunks and posts them, one chunk in
// flight while the next fills. It hashes what it is given and stops at the
// size limit.
type migUploader struct {
	a      *Agent
	ctx    context.Context
	path   string
	limit  int64
	prog   *migProgress
	h      hash.Hash
	off    int64 // bytes given to the uploader
	cur    []byte
	full   chan migChunk
	free   chan []byte
	done   chan struct{}
	err    atomic.Pointer[error]
	closed bool
}

type migChunk struct {
	off  int64
	data []byte
}

var errMigLimit = errors.New("limit")

func (a *Agent) newMigUploader(ctx context.Context, path string, limit int64, prog *migProgress) *migUploader {
	u := &migUploader{a: a, ctx: ctx, path: path, limit: limit, prog: prog, h: sha256.New(),
		full: make(chan migChunk), free: make(chan []byte, 2), done: make(chan struct{})}
	u.free <- make([]byte, 0, agentproto.TransferChunk)
	u.free <- make([]byte, 0, agentproto.TransferChunk)
	go u.poster()
	return u
}

func (u *migUploader) failed() error {
	if p := u.err.Load(); p != nil {
		return *p
	}
	return nil
}

func (u *migUploader) poster() {
	defer close(u.done)
	for c := range u.full {
		if u.failed() == nil {
			if err := u.a.postChunkAt(u.ctx, u.path, c.off, c.data, 5, 3*time.Second, 5*time.Minute); err != nil {
				err = fmt.Errorf("upload to the server: %w", err)
				u.err.CompareAndSwap(nil, &err)
			} else {
				u.prog.sent.Store(c.off + int64(len(c.data)))
			}
		}
		u.free <- c.data[:0]
	}
}

func (u *migUploader) Write(p []byte) (int, error) {
	if err := u.failed(); err != nil {
		return 0, err
	}
	if u.off+int64(len(p)) > u.limit {
		err := fmt.Errorf("the profile is larger than the limit of %d GB (compressed)", u.limit>>30)
		u.err.CompareAndSwap(nil, &err)
		return 0, err
	}
	u.h.Write(p)
	n := 0
	for len(p) > 0 {
		if u.cur == nil {
			select {
			case u.cur = <-u.free:
			case <-u.ctx.Done():
				return n, u.ctx.Err()
			}
		}
		c := copy(u.cur[len(u.cur):agentproto.TransferChunk], p)
		u.cur = u.cur[:len(u.cur)+c]
		p, n = p[c:], n+c
		if len(u.cur) == agentproto.TransferChunk {
			if err := u.send(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// send queues the current chunk; it waits while the previous one is posted.
func (u *migUploader) send() error {
	c := migChunk{off: u.off, data: u.cur}
	u.off += int64(len(u.cur))
	u.cur = nil
	select {
	case u.full <- c:
	case <-u.ctx.Done():
		return u.ctx.Err()
	}
	return u.failed()
}

// Close posts the last chunk when ok and returns the size and hash of the
// stream; with ok false it only stops the poster.
func (u *migUploader) Close(ok bool) (int64, string, error) {
	if u.closed {
		return 0, "", errors.New("closed twice")
	}
	u.closed = true
	var err error
	if ok && len(u.cur) > 0 && u.failed() == nil {
		err = u.send()
	}
	close(u.full)
	<-u.done
	if err == nil {
		err = u.failed()
	}
	if err != nil {
		return u.off, "", err
	}
	return u.off, hex.EncodeToString(u.h.Sum(nil)), nil
}

// migFetch is one downloaded chunk, or the error that ended the download.
type migFetch struct {
	data []byte
	err  error
}

// migrationReader reads the stream from the server: a goroutine downloads
// the next chunk while the restore writes the current one.
type migrationReader struct {
	ch     chan migFetch
	cancel context.CancelFunc
	ctx    context.Context
	size   int64
	off    int64 // bytes handed out
	buf    []byte
	pos    int
	err    error
}

func (a *Agent) newMigrationReader(ctx context.Context, path string, size int64) *migrationReader {
	ctx, cancel := context.WithCancel(ctx)
	r := &migrationReader{ch: make(chan migFetch, 1), cancel: cancel, ctx: ctx, size: size}
	go func() {
		defer close(r.ch)
		for off := int64(0); off < size; {
			data, err := a.getChunkFrom(ctx, path, off)
			switch {
			case err != nil:
			case len(data) == 0:
				err = io.ErrUnexpectedEOF
			case off+int64(len(data)) > size:
				err = errors.New("the server sent more data than the capture has")
			}
			select {
			case r.ch <- migFetch{data, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
			off += int64(len(data))
		}
	}()
	return r
}

func (r *migrationReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.pos >= len(r.buf) {
		if r.off >= r.size {
			return 0, io.EOF
		}
		f, ok := <-r.ch
		switch {
		case !ok:
			r.err = r.ctx.Err()
			if r.err == nil {
				r.err = io.ErrUnexpectedEOF
			}
			return 0, r.err
		case f.err != nil:
			r.err = f.err
			return 0, r.err
		}
		r.buf, r.pos = f.data, 0
	}
	n := copy(p, r.buf[r.pos:])
	r.pos += n
	r.off += int64(n)
	return n, nil
}

// Close stops the download.
func (r *migrationReader) Close() {
	r.cancel()
	for range r.ch {
	}
}

// copyBuffered copies with buf, also when dst has a ReadFrom (os.File's
// falls back to 32 KiB reads for a reader that is not a file).
func copyBuffered(dst io.Writer, src io.Reader, buf []byte) (int64, error) {
	return io.CopyBuffer(struct{ io.Writer }{dst}, struct{ io.Reader }{src}, buf)
}

var migBufPool = sync.Pool{New: func() any { b := make([]byte, migCopyBuf); return &b }}
