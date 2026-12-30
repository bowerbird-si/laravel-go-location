package location

// CachedReaderForTest returns the identity of the active reader without opening a file.
func CachedReaderForTest() any {
	localReaders.Lock()
	defer localReaders.Unlock()
	if localReaders.readerCache[0].reader == nil {
		return nil
	}
	return localReaders.readerCache[0].reader
}
