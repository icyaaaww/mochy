package proto

import "fmt"

// check verifies that exactly the payload named by Type is present and that
// its required fields are set.
func (m Message) check() error {
	set := 0
	for _, p := range []bool{
		m.Challenge != nil, m.Hello != nil, m.Welcome != nil, m.Call != nil,
		m.Cancel != nil, m.Chunk != nil, m.Ack != nil, m.Close != nil,
	} {
		if p {
			set++
		}
	}
	if set != 1 {
		return fmt.Errorf("%w: %d payloads", ErrMalformed, set)
	}
	var ok bool
	switch m.Type {
	case TypeChallenge:
		ok = m.Challenge != nil && len(m.Challenge.Nonce) > 0
	case TypeHello:
		ok = m.Hello != nil && m.Hello.MachineID != ""
	case TypeWelcome:
		ok = m.Welcome != nil && m.Welcome.Epoch > 0
	case TypeCall:
		ok = m.Call != nil && m.Call.ID != "" && m.Call.Kind != "" && m.Call.Epoch > 0 && m.Call.TimeoutMS > 0
	case TypeCancel:
		ok = m.Cancel != nil && m.Cancel.ID != ""
	case TypeChunk:
		ok = m.Chunk != nil && m.Chunk.ID != "" && m.Chunk.Seq > 0 && m.Chunk.Epoch > 0 && m.Chunk.End.valid()
	case TypeAck:
		ok = m.Ack != nil && m.Ack.ID != "" && m.Ack.Seq >= 0
	case TypeClose:
		ok = m.Close != nil && m.Close.Code != ""
	default:
		return fmt.Errorf("%w: type %q", ErrMalformed, m.Type)
	}
	if !ok {
		return fmt.Errorf("%w: %s fields", ErrMalformed, m.Type)
	}
	return nil
}

func (e *End) valid() bool {
	if e == nil {
		return true
	}
	switch e.Outcome {
	case OutcomeCompleted, OutcomeFailed, OutcomeCancelled, OutcomeTimedOut:
		return true
	}
	return false
}
