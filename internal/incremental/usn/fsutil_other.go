//go:build !windows

package usn

func queryJournal(volume string) (*journalState, error) { return nil, ErrUnsupportedPlatform }
func readJournal(volume string, startUSN uint64) ([]record, error) {
	return nil, ErrUnsupportedPlatform
}
func resolveParentPath(volume, fileRef string) (string, error) {
	return "", ErrUnsupportedPlatform
}
