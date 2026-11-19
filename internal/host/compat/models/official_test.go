package models

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// officialSettings lists a credited channel and a plain one.
type officialSettings struct{ settings }

func (officialSettings) OfficialChannels(context.Context, kernel.OwnerID) ([]modelapp.OfficialChannel, error) {
	grant, one := int64(8_420_000), 1
	return []modelapp.OfficialChannel{
		{Key: "managed:ds", Name: "官方渠道", Label: "官方", Models: []string{"flash"}, Grant: &grant},
		{Key: "managed:plain", Name: "Plain", Models: []string{"flash"}, Position: &one},
	}, nil
}

// memBalances is usage's Balance in memory: the first read of an owner's
// balance on a channel grants it; err fails every read.
type memBalances struct {
	m   map[string]int64
	err error
}

func (b *memBalances) Do(_ context.Context, o kernel.OwnerID, ch string, grant int64) (int64, error) {
	if b.err != nil {
		return 0, b.err
	}
	k := string(o) + "/" + ch
	if v, ok := b.m[k]; ok {
		return v, nil
	}
	b.m[k] = grant
	return grant, nil
}

// Ports the balance half of old TestOfficialChannelsList and
// TestOfficialChannelsListFailures: a channel with credits shows the
// owner's balance in credits, granted on this first read and spent
// afterwards; one without shows null. Unlike routing, a balance that
// cannot be read fails the list.
func TestOfficialBalances(t *testing.T) {
	b := &memBalances{m: map[string]int64{}}
	d := &deps{settings: officialSettings{}, balances: b, log: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	d.register(mux)
	const want = `{"channels":[{"id":"managed:ds","name":"官方渠道","label":"官方","models":["flash"],"balance":8.42,"position":null},` +
		`{"id":"managed:plain","name":"Plain","label":"","models":["flash"],"balance":null,"position":1}]}` + "\n"
	if code, body := call(t, mux, http.MethodGet, "/v1/providers/official", nil); code != http.StatusOK || body != want {
		t.Fatalf("first read %d %s", code, body)
	}
	if b.m["alice/managed:ds"] != 8_420_000 || len(b.m) != 1 {
		t.Fatalf("granted %v", b.m)
	}
	b.m["alice/managed:ds"] = 1_500_000
	if _, body := call(t, mux, http.MethodGet, "/v1/providers/official", nil); body != `{"channels":[{"id":"managed:ds","name":"官方渠道","label":"官方","models":["flash"],"balance":1.5,"position":null},`+
		`{"id":"managed:plain","name":"Plain","label":"","models":["flash"],"balance":null,"position":1}]}`+"\n" {
		t.Fatalf("spent %s", body)
	}
	b.err = errors.New("db down")
	if code, _ := call(t, mux, http.MethodGet, "/v1/providers/official", nil); code != http.StatusInternalServerError {
		t.Fatalf("ledger failure hidden: %d", code)
	}
}
