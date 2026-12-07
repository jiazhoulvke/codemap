//go:build !windows

package usn

// libraryReader is unavailable on non-Windows; activeReader always returns
// fsutilReader there, and both backends report ErrUnsupportedPlatform.
type libraryReader struct{}

func (libraryReader) query(volume string) (*journalState, error) { return nil, ErrUnsupportedPlatform }
func (libraryReader) readFrom(volume string, startUSN uint64) ([]record, error) {
	return nil, ErrUnsupportedPlatform
}
func (libraryReader) resolvePath(volume, fileRef string) (string, error) {
	return "", ErrUnsupportedPlatform
}
