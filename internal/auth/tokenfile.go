package auth

import (
	"fmt"
	"os"
	"path/filepath"
)

// PrepareTokenFile proves path can receive a token before one is minted: it
// creates the parent directory (mode 0700) and the file when missing, leaves
// existing contents alone, and sets the file's mode to 0600 so a plaintext
// written later is never readable by others. A failure names the setting to
// change.
func PrepareTokenFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return tokenFileError(path, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec // operator-configured path
	if err != nil {
		return tokenFileError(path, err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return tokenFileError(path, err)
	}
	if err := f.Close(); err != nil {
		return tokenFileError(path, err)
	}
	return nil
}

func tokenFileError(path string, err error) error {
	return fmt.Errorf("token file %s is not writable: %w (set KURRA_BOOTSTRAP_TOKEN_FILE to a writable path)", path, err)
}
