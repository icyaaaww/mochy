package domain

import (
	"fmt"
	"hash/fnv"
)

// The desktop port range sits below the ephemeral ranges of Linux (32768
// up) and macOS and Windows (49152 up), so the system never hands the
// port to an outgoing connection.
const (
	desktopPortLow  = 20000
	desktopPortHigh = 32000
)

// DesktopListen is the loopback address the desktop form listens on by
// default: a port fixed per install, so the page's origin, and with it
// what the page keeps in browser storage, stays the same across launches.
// Different installs spread over the range instead of all contending for
// one port.
func DesktopListen(installID string) string {
	h := fnv.New32a()
	h.Write([]byte(installID)) // hash.Hash writes never fail
	port := desktopPortLow + int(h.Sum32()%(desktopPortHigh-desktopPortLow))
	return fmt.Sprintf("127.0.0.1:%d", port)
}
