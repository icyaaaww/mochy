// Package direct is the server-location egress.Sender: requests leave from
// this process. Host enables p.BlockPrivateNetworks only in the cloud form.
package direct

import (
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/app"
	"github.com/mochyai/mochy/internal/egress/domain"
)

// New returns the Sender for egress.LocationServer, sending through tr
// under policy p.
func New(tr app.DirectTransport, p domain.NetPolicy) egress.Sender {
	return app.NewDirectSender(tr, p)
}
