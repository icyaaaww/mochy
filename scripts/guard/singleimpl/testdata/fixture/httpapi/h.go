package httpapi

// Service has one production implementation (a.Real) and a test fake: reported.
type Service interface{ P(x int) error }
