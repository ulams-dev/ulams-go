package uploads

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/contracts"
)

// clamChunk is the INSTREAM chunk size, the PHP ClamdScanner::CHUNK (64 KiB).
const clamChunk = 64 * 1024

// clamFoundRe matches the clamd infected reply "stream: <signature> FOUND",
// the PHP ClamdScanner::scan's preg_match('/^stream: (.+) FOUND$/').
var clamFoundRe = regexp.MustCompile(`^stream: (.+) FOUND$`)

// ClamdScanner is the Go counterpart of the PHP ClamdScanner
// (api/packages/uploads/src/Scanning/ClamdScanner.php): it streams a local
// file to a clamd daemon over TCP with the INSTREAM protocol. Each chunk is
// a 4-byte big-endian length followed by the data; a zero-length chunk
// terminates the stream. clamd answers "stream: OK" or
// "stream: <signature> FOUND". A rejection is a *contracts.UploadRejected
// with the reason "infected" (carrying the signature) or "scan_failed"; the
// scanner fails closed (the default) or fails open per the
// UPLOADS_CLAMD_FAIL_CLOSED config.
//
// The zero value is not usable: build it with the config values, the way
// newScanner does.
type ClamdScanner struct {
	// Host is the clamd host (the PHP default is "clamav").
	Host string
	// Port is the clamd port (the PHP default is 3310).
	Port int
	// Timeout bounds the connection and the exchange, in seconds (the PHP
	// default is 60). Zero disables the deadline.
	Timeout int
	// FailClosed rejects the upload with "scan_failed" when clamd cannot be
	// reached or answers something unexpected; false lets the file through
	// with a warning. The PHP default is true.
	FailClosed bool
	// Dial opens the connection to the clamd daemon; nil dials
	// Host:Port with net.Dialer. Tests point it at a fake clamd, the way
	// the PHP tests pass a socket-pair connect closure.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// Scan streams the file at path to clamd and answers nil when it is clean.
// An infected file answers a *contracts.UploadRejected with the reason
// "infected" and the signature in the message; a scanner failure answers
// "scan_failed" when the scanner fails closed and nil (with a warning) when
// it fails open.
func (s *ClamdScanner) Scan(ctx context.Context, path string) error {
	reply, err := s.instream(ctx, path)
	if err != nil {
		slog.WarnContext(ctx, "[uploads] virus scan failed", "error", err.Error())
		if s.FailClosed {
			return contracts.NewUploadRejected("scan_failed",
				"The file could not be scanned for viruses; try again later.")
		}

		return nil
	}

	if m := clamFoundRe.FindStringSubmatch(reply); m != nil {
		slog.WarnContext(ctx, "[uploads] infected upload rejected", "signature", m[1])

		return contracts.NewUploadRejected("infected",
			"The file was rejected by the virus scanner ("+m[1]+").")
	}

	if reply != "stream: OK" {
		slog.WarnContext(ctx, "[uploads] unexpected clamd reply", "reply", reply)
		if s.FailClosed {
			return contracts.NewUploadRejected("scan_failed",
				"The file could not be scanned for viruses; try again later.")
		}
	}

	return nil
}

// connect opens the connection to the clamd daemon, the PHP
// ClamdScanner's default connect closure: a TCP connection to Host:Port
// with the configured timeout, failing with "clamd unreachable: ...".
func (s *ClamdScanner) connect(ctx context.Context) (net.Conn, error) {
	address := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))

	var conn net.Conn
	var err error
	if s.Dial != nil {
		conn, err = s.Dial(ctx, "tcp", address)
	} else {
		dialer := &net.Dialer{Timeout: time.Duration(s.Timeout) * time.Second}
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return nil, fmt.Errorf("clamd unreachable: %w", err)
	}

	if s.Timeout > 0 {
		// The PHP sets a per-operation stream timeout; one deadline over
		// the whole exchange bounds the same operations.
		deadline := time.Now().Add(time.Duration(s.Timeout) * time.Second)
		if err := conn.SetDeadline(deadline); err != nil {
			conn.Close()

			return nil, fmt.Errorf("clamd unreachable: %w", err)
		}
	}

	return conn, nil
}

// instream streams the file to clamd with the INSTREAM command and returns
// the trimmed reply. It writes "zINSTREAM\0", then every chunk as a
// 4-byte big-endian length followed by the data, then a zero-length chunk,
// and reads until the reply carries its terminating NUL or the connection
// closes.
func (s *ClamdScanner) instream(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("cannot open upload")
	}
	defer file.Close()

	conn, err := s.connect(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return "", err
	}

	header := make([]byte, 4)
	chunk := make([]byte, clamChunk)
	for {
		n, readErr := file.Read(chunk)
		if n > 0 {
			binary.BigEndian.PutUint32(header, uint32(n))
			if _, err := conn.Write(header); err != nil {
				return "", err
			}
			if _, err := conn.Write(chunk[:n]); err != nil {
				return "", err
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return "", readErr
			}

			break
		}
	}

	binary.BigEndian.PutUint32(header, 0)
	if _, err := conn.Write(header); err != nil {
		return "", err
	}

	var reply []byte
	part := make([]byte, 4096)
	for {
		n, readErr := conn.Read(part)
		if n > 0 {
			reply = append(reply, part[:n]...)
			if bytes.IndexByte(reply, 0) >= 0 {
				break
			}
		}
		if readErr != nil {
			break
		}
	}

	// The PHP trims the reply and strips every NUL; trim() also strips
	// the other whitespace the default cutset carries.
	return strings.Trim(strings.ReplaceAll(string(reply), "\x00", ""), " \t\n\r\x00\x0b"), nil
}