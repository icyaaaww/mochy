package domain

// KeptLines is how many lines p holds in memory.
func KeptLines(p *Pending) int { return len(p.lines) }
