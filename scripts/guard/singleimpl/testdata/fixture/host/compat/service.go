package compat

// A test fake does not make an HTTP input service a port.
type Service interface{ P(x int) error }
