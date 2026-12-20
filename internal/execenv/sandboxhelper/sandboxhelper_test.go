package sandboxhelper

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestFramedConnCloseDoesNotDeadlockWithStalledWrite(t *testing.T) {
	outR, outW := io.Pipe()
	done := make(chan struct{})
	writeStarted := make(chan struct{})
	writeUnblock := make(chan struct{})

	fc := NewFramedConn(Transport{
		ReadOut: outR,
		WriteFrame: func(ctx context.Context, _ []byte) error {
			select {
			case writeStarted <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-writeUnblock:
				return nil
			}
		},
		Close: func() {
			_ = outW.Close()
			_ = outR.Close()
			close(done)
		},
		Done:       done,
		LocalAddr:  DialAddr("local"),
		RemoteAddr: DialAddr("127.0.0.1:8080"),
	})

	writeDone := make(chan error, 1)
	go func() {
		_, err := fc.Write([]byte("hello"))
		writeDone <- err
	}()
	<-writeStarted

	closed := make(chan error, 1)
	go func() { closed <- fc.Close() }()

	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close = %v", err)
		}
	case <-time.After(3 * time.Second):
		close(writeUnblock)
		t.Fatal("Close deadlocked while Write was stalled")
	}

	select {
	case err := <-writeDone:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("stalled Write err = %v, want net.ErrClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stalled Write did not return after Close")
	}
}

func TestFramedConnReadLoopExitsOnCloseWithFullChannel(t *testing.T) {
	outR, outW := io.Pipe()
	done := make(chan struct{})
	var closeOnce sync.Once
	closeAll := func() {
		closeOnce.Do(func() {
			_ = outW.Close()
			_ = outR.Close()
			close(done)
		})
	}
	fc := NewFramedConn(Transport{
		ReadOut:    outR,
		WriteFrame: func(context.Context, []byte) error { return nil },
		Close:      closeAll,
		Done:       done,
		LocalAddr:  DialAddr("local"),
		RemoteAddr: DialAddr("127.0.0.1:8080"),
	})

	// Flood more than 16 frames without calling Read so readCh fills up completely.
	floodDone := make(chan struct{})
	go func() {
		defer close(floodDone)
		var mu sync.Mutex
		for range 40 {
			if err := WriteFrame(outW, &mu, FrameData, []byte("chunk")); err != nil {
				return
			}
		}
	}()

	// Wait until at least one frame has been queued and readCh is likely full, then Close.
	select {
	case <-time.After(50 * time.Millisecond):
	case <-floodDone:
	}

	closed := make(chan error, 1)
	go func() { closed <- fc.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung because readLoop blocked sending to full readCh")
	}
	<-floodDone
}

func TestHandshakeReturnsPromptlyOnEarlyDone(t *testing.T) {
	outR, outW := io.Pipe()
	done := make(chan struct{})
	go func() {
		_ = outW.Close()
		close(done)
	}()
	_, err := Handshake(t.Context(), outR, func() { _ = outW.Close() }, done, func() string { return "helper exited" }, "test")
	if err == nil {
		t.Fatal("expected handshake error on early stream exit")
	}
}

func TestNormalizeArchStrictAllowlist(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"amd64", "amd64", true},
		{"x86_64", "amd64", true},
		{"X86_64", "amd64", true},
		{"arm64", "arm64", true},
		{"aarch64", "arm64", true},
		{"../../etc/passwd", "", false},
		{"amd64/../../secret", "", false},
		{"riscv64", "", false},
		{"i386", "", false},
	} {
		got, ok := NormalizeArch(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeArch(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
	if data, ok := FindHelperBinary(t.TempDir(), "../../etc/passwd"); ok || data != nil {
		t.Fatalf("FindHelperBinary accepted traversal arch: ok=%v len=%d", ok, len(data))
	}
}

func TestFramedConnSetWriteDeadlineWakesInFlightWrite(t *testing.T) {
	outR, outW := io.Pipe()
	done := make(chan struct{})
	writeStarted := make(chan struct{})
	var closeOnce sync.Once
	fc := NewFramedConn(Transport{
		ReadOut: outR,
		WriteFrame: func(ctx context.Context, _ []byte) error {
			select {
			case writeStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		},
		Close: func() {
			closeOnce.Do(func() {
				_ = outW.Close()
				_ = outR.Close()
				close(done)
			})
		},
		Done:       done,
		LocalAddr:  DialAddr("local"),
		RemoteAddr: DialAddr("127.0.0.1:8080"),
	})
	t.Cleanup(func() { _ = fc.Close() })

	writeDone := make(chan error, 1)
	go func() {
		_, err := fc.Write([]byte("blocked"))
		writeDone <- err
	}()
	<-writeStarted

	if err := fc.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("SetWriteDeadline: %v", err)
	}
	select {
	case err := <-writeDone:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("Write err = %v, want timeout net.Error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight Write did not wake on SetWriteDeadline")
	}
}

func TestFramedConnConcurrentReadSafe(t *testing.T) {
	outR, outW := io.Pipe()
	done := make(chan struct{})
	var closeOnce sync.Once
	fc := NewFramedConn(Transport{
		ReadOut:    outR,
		WriteFrame: func(context.Context, []byte) error { return nil },
		Close: func() {
			closeOnce.Do(func() {
				_ = outW.Close()
				_ = outR.Close()
				close(done)
			})
		},
		Done:       done,
		LocalAddr:  DialAddr("local"),
		RemoteAddr: DialAddr("127.0.0.1:8080"),
	})
	t.Cleanup(func() { _ = fc.Close() })

	go func() {
		var mu sync.Mutex
		for range 8 {
			_ = WriteFrame(outW, &mu, FrameData, []byte("abcd"))
		}
		_ = outW.Close()
	}()

	var wg sync.WaitGroup
	var totalMu sync.Mutex
	total := 0
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 2)
			for {
				n, err := fc.Read(buf)
				if n > 0 {
					totalMu.Lock()
					total += n
					totalMu.Unlock()
				}
				if err != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
	if total != 32 {
		t.Fatalf("total bytes read = %d, want 32", total)
	}
}
