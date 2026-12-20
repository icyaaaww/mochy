package sql

import (
	"encoding/json"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// scanner is a query.Row or query.Rows.
type scanner interface{ Scan(...any) error }

// The JSON columns are this package's own stored format, decoupled from
// the domain types' field names.
type (
	metaCol struct {
		DisplayName   string `json:"display_name,omitempty"`
		Hostname      string `json:"hostname,omitempty"`
		OS            string `json:"os,omitempty"`
		Arch          string `json:"arch,omitempty"`
		DaemonVersion string `json:"daemon_version,omitempty"`
		WorkDir       string `json:"work_dir,omitempty"`
		Shell         string `json:"shell,omitempty"`
	}
	capsCol struct {
		Exec      bool   `json:"exec,omitempty"`
		FS        bool   `json:"fs,omitempty"`
		Process   bool   `json:"process,omitempty"`
		HTTPRelay bool   `json:"httprelay,omitempty"`
		Preview   bool   `json:"preview,omitempty"`
		OS        string `json:"os,omitempty"`
		Arch      string `json:"arch,omitempty"`
	}
	outcomeCol struct {
		Kind    uint8  `json:"kind,omitempty"`
		Failure uint8  `json:"failure,omitempty"`
		Cancel  uint8  `json:"cancel,omitempty"`
		Detail  string `json:"detail,omitempty"`
	}
)

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func outcomeOf(o domain.Outcome) outcomeCol {
	return outcomeCol{Kind: uint8(o.Kind), Failure: uint8(o.Failure), Cancel: uint8(o.Cancel), Detail: o.Detail}
}

func (c outcomeCol) outcome() domain.Outcome {
	return domain.Outcome{Kind: domain.OutcomeKind(c.Kind), Failure: domain.FailureKind(c.Failure),
		Cancel: domain.CancelReason(c.Cancel), Detail: c.Detail}
}

// nullTime stores the zero time as NULL.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func timeOf(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

// nullText stores "" as NULL, so unique indexes ignore absent values.
func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func textOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// machineCols are what SaveMachine writes; a read adds the holding end
// (machineReadCols), which only EndHolding writes.
const machineCols = `id, owner, origin, public_key, fingerprint, install, name, meta, caps,
	proto_major, proto_minor, revoked_at, created_at, last_seen_at, version`

const machineReadCols = `id, owner, origin, public_key, fingerprint, install, name, meta, caps,
	proto_major, proto_minor, revoked_at, created_at, last_seen_at, ended_epoch, ended_at, version`

func machineArgs(m *domain.Machine) ([]any, error) {
	s := m.Snapshot()
	meta, err := jsonText(metaCol(s.Meta))
	if err != nil {
		return nil, err
	}
	caps, err := jsonText(capsCol(s.Capabilities))
	if err != nil {
		return nil, err
	}
	return []any{string(s.ID), string(s.Owner), int64(s.Origin), []byte(s.PublicKey), nullText(string(s.Fingerprint)),
		nullText(string(s.Install)), s.Name, meta, caps, int64(s.ProtocolVersion.Major), int64(s.ProtocolVersion.Minor),
		nullTime(s.RevokedAt), nullTime(s.CreatedAt), nullTime(s.LastSeen)}, nil
}

func scanMachine(r scanner) (*domain.Machine, int64, error) {
	var (
		s               domain.MachineSnapshot
		id, owner, name string
		fp, install     *string
		meta, caps      string
		origin, ma, mi  int64
		revoked         *time.Time
		created, seen   *time.Time
		endedAt         *time.Time
		pub             []byte
		endedEpoch, ver int64
	)
	if err := r.Scan(&id, &owner, &origin, &pub, &fp, &install, &name, &meta, &caps, &ma, &mi, &revoked, &created, &seen,
		&endedEpoch, &endedAt, &ver); err != nil {
		return nil, 0, mapErr(err)
	}
	var mc metaCol
	var cc capsCol
	if err := json.Unmarshal([]byte(meta), &mc); err != nil {
		return nil, 0, err
	}
	if err := json.Unmarshal([]byte(caps), &cc); err != nil {
		return nil, 0, err
	}
	s = domain.MachineSnapshot{
		ID: kernel.MachineID(id), Owner: kernel.OwnerID(owner), Origin: domain.Origin(origin),
		PublicKey: pub, Fingerprint: domain.Fingerprint(textOf(fp)), Install: domain.InstallID(textOf(install)),
		Name: name, Meta: domain.Metadata(mc), Capabilities: domain.Capabilities(cc),
		ProtocolVersion: domain.ProtocolVersion{Major: uint16(ma), Minor: uint16(mi)}, RevokedAt: timeOf(revoked),
		CreatedAt: timeOf(created), LastSeen: timeOf(seen),
		HoldingEnded: domain.HoldingEnd{Epoch: domain.Epoch(endedEpoch), At: timeOf(endedAt)},
	}
	return domain.RestoreMachine(s), ver, nil
}

const pairingCols = `id, code, token_digest, public_key, fingerprint, meta, state, expires_at, owner, approver,
	name, via, version`

func pairingArgs(p *domain.Pairing) ([]any, error) {
	s := p.Snapshot()
	meta, err := jsonText(metaCol(s.Meta))
	if err != nil {
		return nil, err
	}
	return []any{string(s.ID), string(s.Code), []byte(s.Token), []byte(s.PublicKey), string(s.Fingerprint), meta,
		int64(s.State), s.ExpiresAt, string(s.Owner), s.Approver, s.Name, string(s.Via)}, nil
}

func scanPairing(r scanner) (*domain.Pairing, int64, error) {
	var (
		id, code, fp, meta, owner, approver, name, via string
		token, pub                                     []byte
		state, ver                                     int64
		expires                                        time.Time
	)
	if err := r.Scan(&id, &code, &token, &pub, &fp, &meta, &state, &expires, &owner, &approver, &name, &via, &ver); err != nil {
		return nil, 0, mapErr(err)
	}
	var mc metaCol
	if err := json.Unmarshal([]byte(meta), &mc); err != nil {
		return nil, 0, err
	}
	return domain.RestorePairing(domain.PairingSnapshot{
		ID: domain.PairingID(id), PublicKey: pub, Fingerprint: domain.Fingerprint(fp), Meta: domain.Metadata(mc),
		Code: domain.PairingCode(code), Token: token, State: domain.PairingState(state), ExpiresAt: expires,
		Owner: kernel.OwnerID(owner), Approver: approver, Name: name, Via: domain.PairVia(via),
	}), ver, nil
}
