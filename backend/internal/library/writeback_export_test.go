package library

func WritebackDirectoryOptionsForTest(rootID, directory string) StartOptions {
	return scopedDirectoryOptions(registeredRoot{ID: rootID, revision: 1}, []string{directory}, nil)
}
