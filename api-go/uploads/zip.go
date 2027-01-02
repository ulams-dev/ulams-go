package uploads

import (
	"fmt"
	"strings"

	"app/contracts"
)

// DefaultLimits returns the PHP ZipLimits defaults
// (api/packages/uploads/src/Zip/ZipLimits.php): 5000 entries, 2 GiB of total
// uncompressed data, 1 GiB per entry and a compression ratio of 200. The
// config-driven constructor (the PHP ZipLimits::fromConfig, reading
// ulams_uploads.zip.<profile>) arrives with the config loader in task
// 101802; until then the limits are built from explicit values on top of
// these defaults.
func DefaultLimits() contracts.ZipLimits {
	return contracts.ZipLimits{
		MaxEntries:      5000,
		MaxUncompressed: 2 * 1024 * 1024 * 1024,
		MaxEntrySize:    1024 * 1024 * 1024,
		MaxRatio:        200,
	}
}

// Normalise is the Go counterpart of the PHP ZipInspector::normalise
// (api/packages/uploads/src/Zip/ZipInspector.php): it normalises an archive
// entry name to a relative path — forward slashes, no empty or "." segments,
// no trailing slash — or rejects it with a contracts.UploadRejected. The
// reason codes are the PHP ones: invalid_name for control characters,
// zip_slip for backslashes and ".." segments, absolute_path for a leading
// slash or a drive letter.
func Normalise(name string) (string, error) {
	if name == "" {
		return "", nil
	}

	// The PHP checks the raw bytes: any control character (0x00-0x1F) or
	// DEL (0x7F) rejects the name.
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7F {
			return "", contracts.NewUploadRejected("invalid_name",
				"The archive contains a file name with control characters.")
		}
	}

	if strings.Contains(name, "\\") {
		return "", contracts.NewUploadRejected("zip_slip",
			fmt.Sprintf("The archive contains a path with a backslash (%s).", name))
	}

	if strings.HasPrefix(name, "/") || hasDriveLetter(name) {
		return "", contracts.NewUploadRejected("absolute_path",
			fmt.Sprintf("The archive contains an absolute path (%s).", name))
	}

	var segments []string
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			return "", contracts.NewUploadRejected("zip_slip",
				fmt.Sprintf("The archive contains a path that leaves its folder (%s).", name))
		}
		segments = append(segments, segment)
	}

	return strings.Join(segments, "/"), nil
}

// hasDriveLetter reports whether the name starts with a Windows drive letter
// ("C:"), the PHP preg_match('/^[A-Za-z]:/', $name).
func hasDriveLetter(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}

	return (name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')
}

// printable is the Go counterpart of the PHP ZipInspector::printable: control
// characters become "?", and the name is truncated to 120 characters with an
// ellipsis, so a hostile name cannot flood the log. The PHP truncates by
// display width (mb_strimwidth); the port truncates by runes.
func printable(name string) string {
	bytes := []byte(name)
	for i, c := range bytes {
		if c < 0x20 || c == 0x7F {
			bytes[i] = '?'
		}
	}

	truncated := string(bytes)
	if len([]rune(truncated)) > 120 {
		return string([]rune(truncated)[:119]) + "…"
	}

	return truncated
}