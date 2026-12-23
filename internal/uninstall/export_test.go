package uninstall

// SetLongPathNameForTest replaces the 8.3 expander (sandbox tests only) and
// returns a restore function.
func SetLongPathNameForTest(f func(string) string) func() {
	old := longPathName
	longPathName = f
	return func() { longPathName = old }
}
