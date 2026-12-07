package usn

// fsutilReader implements journalReader via the built-in `fsutil` command.
type fsutilReader struct{}

func (fsutilReader) query(volume string) (*journalState, error) { return queryJournal(volume) }
func (fsutilReader) readFrom(volume string, startUSN uint64) ([]record, error) {
	return readJournal(volume, startUSN)
}
func (fsutilReader) resolvePath(volume, fileRef string) (string, error) {
	return resolveParentPath(volume, fileRef)
}
