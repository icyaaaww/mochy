package proto

// PreviewRequest addresses a loopback connection on the selected device.
// Open takes only a port. Later operations use the same opaque ID.
type PreviewRequest struct {
	ID     string
	Action string
	Port   uint16
	Size   int
	Data   []byte
}

// PreviewReadResult distinguishes a read timeout from the end of the stream.
type PreviewReadResult struct {
	Data []byte
	EOF  bool
}
