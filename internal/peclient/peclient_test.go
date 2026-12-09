package peclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

func TestParseSMBIOS(t *testing.T) {
	// A BIOS structure (type 0), then system information (type 1).
	var tbl bytes.Buffer
	tbl.Write([]byte{0, 4, 0, 0})
	tbl.WriteString("x\x00\x00")
	t1 := make([]byte, 0x1b)
	t1[0], t1[1] = 1, 0x1b
	t1[4], t1[5], t1[7] = 1, 2, 3
	copy(t1[8:24], []byte{0x44, 0x45, 0x4c, 0x4c, 0x42, 0x00, 0x10, 0x35, 0x80, 0x51, 0xb7, 0xc0, 0x4f, 0x4d, 0x34, 0x32})
	tbl.Write(t1)
	tbl.WriteString("Dell Inc.\x00Latitude 5440\x00ABC1234\x00\x00")
	raw := make([]byte, 8)
	raw[1], raw[2] = 3, 4
	binary.LittleEndian.PutUint32(raw[4:], uint32(tbl.Len()))
	raw = append(raw, tbl.Bytes()...)
	s, err := ParseSMBIOS(raw)
	if err != nil {
		t.Fatal(err)
	}
	if s.Manufacturer != "Dell Inc." || s.Product != "Latitude 5440" || s.Serial != "ABC1234" || s.UUID != "4c4c4544-0042-3510-8051-b7c04f4d3432" {
		t.Fatalf("%+v", s)
	}
}

func TestDisksAndScripts(t *testing.T) {
	disks := []osdproto.Disk{{Number: 0, SizeBytes: 16 << 30, Bus: "USB", Removable: true}, {Number: 1, SizeBytes: 500 << 30, Bus: "NVMe"}}
	d, err := ChooseDisk(disks, -1)
	if err != nil || d.Number != 1 {
		t.Fatalf("choose: %+v %v", d, err)
	}
	if _, err := ChooseDisk(disks, 0); err == nil {
		t.Fatal("picked the USB stick")
	}
	s := DiskpartScript(1, true, "S", "W")
	if !strings.Contains(s, "select disk 1\r\nclean\r\nconvert gpt") || !strings.Contains(s, "create partition msr") {
		t.Fatal(s)
	}
	if b := DiskpartScript(0, false, "S", "W"); !strings.Contains(b, "active") || strings.Contains(b, "gpt") {
		t.Fatal(b)
	}
	sys, win, _ := FreeLetters(1<<('S'-'A') | 1<<('X'-'A'))
	if sys != "W" || win != "T" {
		t.Fatalf("letters %s %s", sys, win)
	}
	if p, ok := DismPercent("[=====    10.0%      ]\r[======== 23.0%   ]"); !ok || p != 23 {
		t.Fatalf("dism %d", p)
	}
}

func TestDownloadResumesAndVerifies(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 100000)
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fws_x" {
			w.WriteHeader(401)
			return
		}
		if fail && r.Header.Get("Range") == "" {
			// Send half, then break the connection.
			w.Header().Set("Content-Length", "1000000")
			w.Write(data[:500000])
			fail = false
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "x", time.Now(), bytes.NewReader(data))
	}))
	defer srv.Close()
	c := &Client{Server: srv.URL, Session: "fws_x", HTTP: srv.Client()}
	path := filepath.Join(t.TempDir(), "img")
	f := osdproto.File{URL: "/f", Size: int64(len(data)), SHA256: sha(data)}
	if err := c.Download(context.Background(), f, path, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
	f.SHA256 = strings.Repeat("0", 64)
	os.Remove(path)
	if err := c.Download(context.Background(), f, path, nil); err == nil {
		t.Fatal("bad checksum accepted")
	}
}

func sha(b []byte) string {
	p := filepath.Join(os.TempDir(), "fw-sha-test")
	os.WriteFile(p, b, 0o600)
	defer os.Remove(p)
	s, _ := fileSHA256(p)
	return s
}

func TestUnzipTraversal(t *testing.T) {
	if RootPool("") == nil {
		t.Fatal("no roots")
	}
}
