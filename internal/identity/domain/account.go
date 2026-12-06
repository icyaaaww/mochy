package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// Account is the identity snapshot of one authenticated subject. Owner is
// fixed at registration; admin is never stored. The deployment maintains
// the profile: a login only fills a field that is still empty.
type Account struct {
	ref    SubjectRef
	owner  kernel.OwnerID
	name   DisplayName
	avatar AvatarRef
	zone   TimeZone
}

// AccountRegistered is emitted when an account is first created.
type AccountRegistered struct {
	Owner kernel.OwnerID
	Ref   SubjectRef
	Kind  IssuerKind
}

// ProfileChanged is emitted when the display name, avatar or time zone
// actually changes.
type ProfileChanged struct {
	Owner       kernel.OwnerID
	DisplayName DisplayName
	Avatar      AvatarRef
	TimeZone    TimeZone
}

// Register creates the account of ref under owner. Only ref is validated;
// the name is normalized, never rejected.
func Register(ref SubjectRef, owner kernel.OwnerID, name string) (Account, AccountRegistered, error) {
	if err := ref.validate(); err != nil {
		return Account{}, AccountRegistered{}, err
	}
	if owner == "" {
		return Account{}, AccountRegistered{}, fmt.Errorf("%w: empty owner", ErrInvalidSubjectRef)
	}
	acc := Account{ref: ref, owner: owner, name: NormalizeDisplayName(name, ref)}
	return acc, AccountRegistered{Owner: owner, Ref: ref, Kind: ref.Issuer.Kind()}, nil
}

// AccountSnapshot is the stored form of an Account.
type AccountSnapshot struct {
	Ref         SubjectRef
	Owner       kernel.OwnerID
	DisplayName DisplayName
	Avatar      AvatarRef
	TimeZone    TimeZone
}

// RestoreAccount rebuilds an account from storage.
func RestoreAccount(s AccountSnapshot) Account {
	return Account{ref: s.Ref, owner: s.Owner, name: s.DisplayName, avatar: s.Avatar, zone: s.TimeZone}
}

// Snapshot returns the stored form.
func (a Account) Snapshot() AccountSnapshot {
	return AccountSnapshot{Ref: a.ref, Owner: a.owner, DisplayName: a.name, Avatar: a.avatar, TimeZone: a.zone}
}

func (a Account) Ref() SubjectRef          { return a.ref }
func (a Account) Owner() kernel.OwnerID    { return a.owner }
func (a Account) DisplayName() DisplayName { return a.name }
func (a Account) Avatar() AvatarRef        { return a.avatar }
func (a Account) TimeZone() TimeZone       { return a.zone }
func (a Account) changed() ProfileChanged {
	return ProfileChanged{Owner: a.owner, DisplayName: a.name, Avatar: a.avatar, TimeZone: a.zone}
}
func (a Account) profileEqual(b Account) bool {
	return a.name == b.name && a.avatar == b.avatar && a.zone == b.zone
}

func (a *Account) apply(next Account) (ProfileChanged, bool) {
	if a.profileEqual(next) {
		return ProfileChanged{}, false
	}
	*a = next
	return a.changed(), true
}

// FillName takes a provider's name when the account has none of its own
// yet, i.e. it still shows the subject Register fell back to. A name the
// account already has is kept, whatever the provider says now.
func (a *Account) FillName(raw string) (ProfileChanged, bool) {
	s := truncateName(raw)
	if s == "" || a.name != NormalizeDisplayName("", a.ref) {
		return ProfileChanged{}, false
	}
	next := *a
	next.name = DisplayName(s)
	return a.apply(next)
}

// SetDisplayName sets a user-chosen name; bool is false when it is unchanged.
func (a *Account) SetDisplayName(raw string) (ProfileChanged, bool, error) {
	name, err := ParseDisplayName(raw)
	if err != nil {
		return ProfileChanged{}, false, err
	}
	next := *a
	next.name = name
	e, ok := a.apply(next)
	return e, ok, nil
}

// SetAvatar points the avatar at key, which must lie under AvatarPrefix.
func (a *Account) SetAvatar(key FileKey) (ProfileChanged, bool, error) {
	if err := checkAvatarKey(key); err != nil {
		return ProfileChanged{}, false, err
	}
	next := *a
	next.avatar = AvatarRef{Kind: AvatarFile, Key: key}
	e, ok := a.apply(next)
	return e, ok, nil
}

// ClearAvatar removes the avatar; bool is false when there was none.
func (a *Account) ClearAvatar() (ProfileChanged, bool) {
	next := *a
	next.avatar = AvatarRef{}
	return a.apply(next)
}

// SetTimeZone sets the user's time zone; bool is false when it is unchanged.
func (a *Account) SetTimeZone(z TimeZone) (ProfileChanged, bool) {
	next := *a
	next.zone = z
	return a.apply(next)
}
