package uploads_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/contracts"
	"app/uploads"
)

// The port of api/packages/uploads/tests/Unit/ClamdScannerTest.php. The PHP
// fakes clamd with stream_socket_pair; the Go test uses a real TCP listener
// on 127.0.0.1:0 driven by the injectable dial function.

// eicar is the EICAR anti-virus test string (harmless by definition), the
// PHP test's EICAR constant.
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

// writeEicarFile writes the EICAR test string to a fresh file and answers
// its path, the PHP test's setUp.
func writeEicarFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ulams-av-eicar")
	if err := os.WriteFile(path, []byte(eicar), 0o600); err != nil {
		t.Fatalf("writing the EICAR file: %v", err)
	}

	return path
}

// scanContext answers a context carrying a deadline, so a hanging
// connection fails the test instead of stalling the loop.
func scanContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	return ctx
}

// startFakeClamd starts a TCP listener standing in for clamd, the Go
// counterpart of the PHP test's stream_socket_pair: it accepts one
// connection, writes reply up front, then records everything the scanner
// sends until the scanner closes its side. The returned dial function
// points a ClamdScanner at the listener; the returned channel carries the
// bytes the scanner sent.
func startFakeClamd(t *testing.T, reply string) (
	dial func(ctx context.Context, network, address string) (net.Conn, error),
	sent <-chan []byte,
) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("starting the fake clamd listener: %v", err)
	}

	received := make(chan []byte, 1)

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			received <- nil

			return
		}
		defer conn.Close()

		if _, err := conn.Write([]byte(reply)); err != nil {
			received <- nil

			return
		}

		// ReadAll ends when the scanner closes its side after the reply.
		payload, _ := io.ReadAll(conn)
		received <- payload
	}()

	dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer

		return dialer.DialContext(ctx, "tcp", listener.Addr().String())
	}

	return dial, received
}

// TestClamdScannerSendsTheInstreamProtocolAndAcceptsACleanFile ports
// testSendsTheInstreamProtocolAndAcceptsACleanFile: the scanner writes
// "zINSTREAM\0", then the file as one length-prefixed chunk, then a
// zero-length terminator, and accepts "stream: OK".
func TestClamdScannerSendsTheInstreamProtocolAndAcceptsACleanFile(t *testing.T) {
	dial, sent := startFakeClamd(t, "stream: OK\x00")

	scanner := &uploads.ClamdScanner{Timeout: 5, FailClosed: true, Dial: dial}

	if err := scanner.Scan(scanContext(t), writeEicarFile(t)); err != nil {
		t.Fatalf("scanning a clean file: %v", err)
	}

	var payload []byte
	select {
	case payload = <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the fake clamd never saw the stream")
	}
	if payload == nil {
		t.Fatal("the fake clamd failed to accept the connection")
	}

	prefix := "zINSTREAM\x00"
	if !bytes.HasPrefix(payload, []byte(prefix)) {
		t.Fatalf("the stream does not start with %q: %q", prefix, payload)
	}

	// The rest is the PHP's pack('N', strlen($chunk)) . $chunk .
	// pack('N', 0): a 4-byte big-endian length, the data, the terminator.
	want := make([]byte, 0, len(eicar)+8)
	length := make([]byte, 4)
	binary.BigEndian.PutUint32(length, uint32(len(eicar)))
	want = append(want, length...)
	want = append(want, eicar...)
	want = append(want, 0, 0, 0, 0)

	if got := payload[len(prefix):]; !bytes.Equal(got, want) {
		t.Fatalf("the INSTREAM chunks are wrong:\n got %v\nwant %v", got, want)
	}
}

// TestClamdScannerRejectsAnInfectedFile ports testRejectsAnInfectedFile: an
// infected reply answers a contracts.UploadRejected with the reason
// "infected" and the signature in the message.
func TestClamdScannerRejectsAnInfectedFile(t *testing.T) {
	dial, _ := startFakeClamd(t, "stream: Eicar-Test-Signature FOUND\x00")

	scanner := &uploads.ClamdScanner{Timeout: 5, FailClosed: true, Dial: dial}

	err := scanner.Scan(scanContext(t), writeEicarFile(t))

	var rejected *contracts.UploadRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("expected the EICAR file to be rejected, got %v", err)
	}
	if rejected.Reason != "infected" {
		t.Fatalf("the rejection reason is %q, want %q", rejected.Reason, "infected")
	}
	if !strings.Contains(rejected.Message, "Eicar-Test-Signature") {
		t.Fatalf("the rejection message %q does not carry the signature", rejected.Message)
	}
}

// TestClamdScannerFailsClosedWhenClamdIsUnreachable ports
// testFailsClosedWhenClamdIsUnreachable: an unreachable clamd answers a
// contracts.UploadRejected with the reason "scan_failed" and the PHP's
// message.
func TestClamdScannerFailsClosedWhenClamdIsUnreachable(t *testing.T) {
	scanner := &uploads.ClamdScanner{
		Timeout:    5,
		FailClosed: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("connection refused")
		},
	}

	err := scanner.Scan(scanContext(t), writeEicarFile(t))

	var rejected *contracts.UploadRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("expected a scan_failed rejection, got %v", err)
	}
	if rejected.Reason != "scan_failed" {
		t.Fatalf("the rejection reason is %q, want %q", rejected.Reason, "scan_failed")
	}
	if want := "The file could not be scanned for viruses; try again later."; rejected.Message != want {
		t.Fatalf("the rejection message is %q, want %q", rejected.Message, want)
	}
}

// TestClamdScannerCanFailOpen ports testCanFailOpen: a fail-open scanner
// lets the file through when clamd is down, logging a warning.
func TestClamdScannerCanFailOpen(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	scanner := &uploads.ClamdScanner{
		Timeout:    5,
		FailClosed: false,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("down")
		},
	}

	if err := scanner.Scan(scanContext(t), writeEicarFile(t)); err != nil {
		t.Fatalf("a fail-open scanner should pass the file through, got %v", err)
	}

	if !strings.Contains(logs.String(), "[uploads] virus scan failed") {
		t.Fatalf("the fail-open path did not log a warning; logs: %q", logs.String())
	}
}