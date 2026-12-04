package execenv

// ContentHashMax exposes RootFS's tiered version threshold for tests.
const ContentHashMax = contentHashMax

// SetBeforeSecondStatForTest registers a hook invoked between a large RootFS
// Read's bounded read and its post-read fstat check.
func (f *RootFS) SetBeforeSecondStatForTest(fn func()) {
	f.beforeSecondStat = fn
}
