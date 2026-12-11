package agent

import (
	"bytes"
	"testing"
	"time"
)

func TestCoalesceJoinsBurst(t *testing.T) {
	in := make(chan []byte, 8)
	out := coalesce(in, 50*time.Millisecond, 1<<20)
	in <- []byte("\x1b[?25l\x1b[H")
	in <- []byte("progress ")
	in <- []byte("ooooo\x1b[?25h")
	got := <-out
	if want := []byte("\x1b[?25l\x1b[Hprogress ooooo\x1b[?25h"); !bytes.Equal(got, want) {
		t.Fatalf("batch = %q, want %q", got, want)
	}
	close(in)
	if _, ok := <-out; ok {
		t.Fatal("out not closed after in")
	}
}

func TestCoalesceRespectsLimitAndQuiet(t *testing.T) {
	in := make(chan []byte, 8)
	out := coalesce(in, 5*time.Millisecond, 4)
	in <- []byte("abc")
	in <- []byte("def")
	in <- []byte("g")
	if got := string(<-out); got != "abcdef" {
		t.Fatalf("first batch = %q", got)
	}
	if got := string(<-out); got != "g" {
		t.Fatalf("second batch = %q", got)
	}
	time.Sleep(20 * time.Millisecond)
	in <- []byte("later")
	if got := string(<-out); got != "later" {
		t.Fatalf("third batch = %q", got)
	}
	close(in)
	for range out {
	}
}
