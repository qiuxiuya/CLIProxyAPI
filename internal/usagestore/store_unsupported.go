//go:build solaris || illumos

package usagestore

import "errors"

// Open reports that the embedded usage store is unavailable on this platform
// because the pure-Go SQLite driver does not support Solaris/Illumos.
func Open(string) (*Store, error) {
	return nil, errors.New("embedded usage statistics store is not supported on this platform")
}
