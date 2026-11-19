package kernel

// Principal is the caller as every entry point sees it: the Owner scope it
// acts in, its subject, its display name and whether it is an admin.
// The identity service maps it from the authenticated external identity.
type Principal struct {
	Owner       OwnerID
	Subject     string
	DisplayName string
	Admin       bool
}
