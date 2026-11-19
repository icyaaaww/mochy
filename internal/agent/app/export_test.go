package app

// FakeStore is the in-memory store the app tests run on, for the contract
// suite to hold to the same cases as the SQL store.
func FakeStore() (Presets, Promotions, Transactor, Binder) {
	w := newWorld()
	a := fakeAtomic{w}
	return fakePresets{w}, fakePromotions{w}, a, a.bind
}
