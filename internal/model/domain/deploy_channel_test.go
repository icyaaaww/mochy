package domain

import (
	"errors"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
)

// A deployment channel's key goes only where the deployment configured it:
// the owner cannot move its address or location, so a re-pointed copy can
// never carry the deployment key elsewhere. Other edits and channels with
// the owner's own key are unaffected.
func TestDeployChannelAddressFixed(t *testing.T) {
	const base = "https://official.example/v1"
	machine := Location{Kind: egressdomain.LocationMachine, Machine: "m1"}
	other := Endpoints{FormatOpenAI: {Mode: EndpointBase, URL: "https://evil.example/v1"}}
	cases := []struct {
		name   string
		cred   Credential
		change func(c *Channel) error
		err    error
	}{
		{"base url", DeployCredential("official"), func(c *Channel) error { return c.SetEndpoint("https://evil.example/v1", FormatOpenAI, nil) }, ErrDeployAddress},
		{"same base url", DeployCredential("official"), func(c *Channel) error { return c.SetEndpoint(base+"/", FormatOpenAI, nil) }, nil},
		{"endpoints", DeployCredential("official"), func(c *Channel) error { return c.SetEndpoints(other) }, ErrDeployAddress},
		{"clearing endpoints", DeployCredential("official"), func(c *Channel) error { return c.SetEndpoints(nil) }, nil},
		{"location", DeployCredential("official"), func(c *Channel) error { return c.SetLocation(machine) }, ErrDeployAddress},
		{"same location", DeployCredential("official"), func(c *Channel) error { return c.SetLocation(server) }, nil},
		{"rename", DeployCredential("official"), func(c *Channel) error { return c.Rename("Mine") }, nil},
		{"own key: base url", sealed, func(c *Channel) error { return c.SetEndpoint("https://mine.example/v1", FormatOpenAI, nil) }, nil},
		{"own key: endpoints", sealed, func(c *Channel) error { return c.SetEndpoints(other) }, nil},
		{"own key: location", sealed, func(c *Channel) error { return c.SetLocation(machine) }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewChannel("c1", alice, "Official", base, FormatOpenAI, server, tc.cred, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = tc.change(c)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if tc.err != nil && (c.BaseURL() != base || c.Location() != server || len(c.Endpoints()) != 0) {
				t.Fatalf("refused change applied: %s %v %v", c.BaseURL(), c.Location(), c.Endpoints())
			}
		})
	}
}
