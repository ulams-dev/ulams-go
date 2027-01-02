package tests

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ZipFixture is one entry of a zip fixture built by MakeZip: Name is the
// entry name (a name ending in "/" is a directory entry), Contents the entry
// data — the link target for a symlink — and Symlink marks a symlink entry,
// the Go counterpart of the PHP ZipFixtures trait's $symlinks map.
type ZipFixture struct {
	Name     string
	Contents string
	Symlink  bool
}

// ScormManifest is the SCORM 1.2 manifest the PHP ZipFixtures::makeScormZip
// writes into its fixture.
const ScormManifest = `<?xml version="1.0" encoding="UTF-8"?>
<manifest identifier="ulams.fixture" version="1"
  xmlns="http://www.imsproject.org/xsd/imscp_rootv1p1p2"
  xmlns:adlcp="http://www.adlnet.org/xsd/adlcp_rootv1p2">
  <metadata><schema>ADL SCORM</schema><schemaversion>1.2</schemaversion></metadata>
  <organizations default="org">
    <organization identifier="org">
      <title>Fixture</title>
      <item identifier="item_1" identifierref="res_1"><title>Fixture SCO</title></item>
    </organization>
  </organizations>
  <resources>
    <resource identifier="res_1" type="webcontent" adlcp:scormtype="sco" href="index.html">
      <file href="index.html"/>
    </resource>
  </resources>
</manifest>
`

// MakeZip builds a zip fixture with the given entries, in order, and answers
// its path; the file is removed when the test finishes. It is the Go
// counterpart of the PHP ZipFixtures::makeZip trait method (no binary
// fixtures in the repository): a name ending in "/" is a directory entry, and
// a Symlink entry is a symlink whose contents are the link target, carrying
// the Unix symlink mode bits the PHP setExternalAttributesName writes
// (OPSYS_UNIX, 0120777 << 16).
func MakeZip(t testing.TB, entries ...ZipFixture) string {
	t.Helper()

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)

	for _, entry := range entries {
		fh := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate}
		if entry.Symlink {
			fh.SetMode(os.ModeSymlink | 0o777)
		}

		fw, err := w.CreateHeader(fh)
		if err != nil {
			t.Fatalf("building the zip fixture: %v", err)
		}
		if !strings.HasSuffix(entry.Name, "/") {
			if _, err := fw.Write([]byte(entry.Contents)); err != nil {
				t.Fatalf("building the zip fixture: %v", err)
			}
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("building the zip fixture: %v", err)
	}

	return writeZipFixture(t, buf.Bytes())
}

// MakeScormZip builds a valid SCORM 1.2 package with one SCO, optionally with
// extra (hostile) entries and symlinks, the Go counterpart of the PHP
// ZipFixtures::makeScormZip.
func MakeScormZip(t testing.TB, extra, symlinks []ZipFixture) string {
	t.Helper()

	entries := []ZipFixture{
		{Name: "imsmanifest.xml", Contents: ScormManifest},
		{Name: "index.html", Contents: "<!doctype html><title>Fixture</title><p>SCO</p>"},
	}
	entries = append(entries, extra...)
	entries = append(entries, symlinks...)

	return MakeZip(t, entries...)
}

// MakeZipBomb builds a zip whose single entry inflates to megabytes of zeros
// (a compression ratio of about 1000:1), the Go counterpart of the PHP
// ZipFixtures::makeZipBomb. A non-empty prefixManifest is written as an
// imsmanifest.xml entry before the bomb.
func MakeZipBomb(t testing.TB, megabytes int, prefixManifest string) string {
	t.Helper()

	entries := []ZipFixture{
		{Name: "bomb.bin", Contents: strings.Repeat("\x00", megabytes*1024*1024)},
	}
	if prefixManifest != "" {
		entries = append([]ZipFixture{{Name: "imsmanifest.xml", Contents: prefixManifest}}, entries...)
	}

	return MakeZip(t, entries...)
}

// MakeLyingZip builds the forged zip fixture: a.txt holds "small" (5 bytes,
// honest) and b.txt holds 64 KiB of "b", but b.txt's central directory record
// declares 5 uncompressed bytes — the central directory lies about the size,
// the way a forged archive can. The safe extractor counts the real bytes and
// must catch it. It is the Go counterpart of the PHP SafeExtractorTest's
// lying inspector, moved into the archive itself: the PHP test forges the
// inspector, the port forges the archive, because the Go zip reader trusts
// the central directory for the compressed size and the extractor reads the
// real data through it.
func MakeLyingZip(t testing.TB) string {
	t.Helper()

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)

	fw, err := w.CreateHeader(&zip.FileHeader{Name: "a.txt", Method: zip.Store})
	if err != nil {
		t.Fatalf("building the lying zip fixture: %v", err)
	}
	if _, err := fw.Write([]byte("small")); err != nil {
		t.Fatalf("building the lying zip fixture: %v", err)
	}

	fw, err = w.CreateHeader(&zip.FileHeader{Name: "b.txt", Method: zip.Store})
	if err != nil {
		t.Fatalf("building the lying zip fixture: %v", err)
	}
	if _, err := fw.Write(bytes.Repeat([]byte("b"), 64*1024)); err != nil {
		t.Fatalf("building the lying zip fixture: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("building the lying zip fixture: %v", err)
	}

	lieUncompressedSize(t, buf.Bytes(), "b.txt", 5)

	return writeZipFixture(t, buf.Bytes())
}

// writeZipFixture writes the fixture bytes to a file in the test's temporary
// directory and answers its path.
func writeZipFixture(t testing.TB, data []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "fixture.zip")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("writing the zip fixture: %v", err)
	}

	return path
}

// lieUncompressedSize rewrites the central directory record of the named
// entry so it declares the given uncompressed size, smaller than the data the
// archive actually holds. The local file headers and the data are left alone;
// the Go zip reader trusts the central directory.
func lieUncompressedSize(t testing.TB, data []byte, name string, size uint32) {
	t.Helper()

	// The end-of-central-directory record sits at the end of the archive
	// (the writer writes no comment); its bytes 16-20 hold the central
	// directory offset.
	eocd := len(data) - 22
	if eocd < 0 || binary.LittleEndian.Uint32(data[eocd:eocd+4]) != 0x06054b50 {
		t.Fatal("the lying zip fixture has no end-of-central-directory record")
	}
	offset := int(binary.LittleEndian.Uint32(data[eocd+16 : eocd+20]))

	// Walk the central directory records and patch the named entry.
	for offset < len(data) {
		if binary.LittleEndian.Uint32(data[offset:offset+4]) != 0x02014b50 {
			t.Fatal("the lying zip fixture has a malformed central directory")
		}
		nameLen := int(binary.LittleEndian.Uint16(data[offset+28 : offset+30]))
		extraLen := int(binary.LittleEndian.Uint16(data[offset+30 : offset+32]))
		commentLen := int(binary.LittleEndian.Uint16(data[offset+32 : offset+34]))

		if string(data[offset+46:offset+46+nameLen]) == name {
			binary.LittleEndian.PutUint32(data[offset+24:offset+28], size)
			return
		}

		offset += 46 + nameLen + extraLen + commentLen
	}

	t.Fatalf("the lying zip fixture holds no entry named %q", name)
}