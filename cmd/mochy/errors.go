package main

import "errors"

// Errors that stop the reconnect loop for good: reconnecting cannot help.
var (
	// errRevoked: the server no longer accepts this key.
	errRevoked = errors.New("this machine was revoked or is unknown to the server; run `mochy` to pair it again")
	// errReplaced: another instance connected with the same key. Reconnecting
	// would only take the connection back and forth between the two.
	errReplaced = errors.New("another mochy connected as this machine and took over; stopping this one")
	// errProtocol: the server cannot talk to this client version. The
	// pairing is kept: an upgraded client connects with it.
	errProtocol = errors.New("the server does not support this mochy version; reinstall it with the command in Settings → Devices")
)
