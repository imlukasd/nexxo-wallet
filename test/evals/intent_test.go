// nexxo-fp: 9207e33a
package evals

import "testing"

func TestIndependentIntent(t *testing.T) {
	t.Run("four_wallets", func(t *testing.T) {
		s := start(t, nil, "alice", "binh", "chi", "dung")
		plan := []receipt{
			s.instruction("alice", "binh", 1, 120000, "posted"),
			s.instruction("chi", "dung", 2, 120000, "posted"),
			s.instruction("alice", "binh", 3, 1000000, "insufficient_funds"),
			s.instruction("alice", "alice", 4, 10000, "self_transfer"),
			s.instruction("chi", "missing", 5, 10000, "recipient_not_found"),
		}
		var bound []receipt
		for _, p := range plan {
			bound = append(bound, s.send(p))
		}
		s.verify(bound...)
		for _, p := range bound {
			s.send(p)
		}
		changed := plan[0]
		changed.to = "dung"
		s.call(s.post(changed), 409)
		invalid := plan[1]
		invalid.key = ""
		s.call(s.post(invalid), 400)
		s.verify(bound...)
	})
	t.Run("equal_instructions", func(t *testing.T) {
		s := start(t, nil, "alice", "binh")
		first := s.instruction("alice", "binh", 1, 120000, "posted")
		second := s.instruction("alice", "binh", 2, 120000, "posted")
		a, b := s.send(first), s.send(second)
		if a.id == b.id {
			t.Fatal("distinct intents share a decision")
		}
		s.send(b)
		s.send(a)
		s.verify(a, b)
	})
}
