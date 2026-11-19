package httpapi

type fakeService struct{}

func (fakeService) P(int) error { return nil }
