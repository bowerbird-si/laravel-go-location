package location

// CachedReaderForTest returns the identity of the active reader without opening a file.
func CachedReaderForTest() any {
	localReaders.Lock()
	defer localReaders.Unlock()
	if localReaders.current.reader == nil {
		return nil
	}
	return localReaders.current.reader
}
