// Package wire is host's composition root: the job kinds, key
// preparation, the migration list, the route table, the stacks that build
// each context's use cases, and the Runtime that serves them. It holds no
// cross-context adapters: an upper context calls a lower one's use cases
// directly. It imports no form-selected provider; cmd injects those
// through host/app.ProviderCatalog.
package wire
