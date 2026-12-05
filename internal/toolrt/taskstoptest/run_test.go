package taskstoptest_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/toolrt/taskstoptest"
)

// reference is the smallest stopper the contract describes: tasks keyed by
// id, visible only to their owner and tree, ended once.
type reference struct {
	mu    sync.Mutex
	tasks map[string]*task
}

type task struct {
	owner  kernel.OwnerID
	tree   kernel.TreeID
	status string
}

func (r *reference) StopTask(_ context.Context, sc toolrt.Scope, id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok || t.owner != sc.Owner || t.tree != sc.Tree {
		return "", toolrt.ErrTaskNotFound
	}
	if t.status == "active" {
		t.status = taskstoptest.StatusCancelled
	}
	b, err := json.Marshal(map[string]string{"id": id, "tool": "Monitor", "status": t.status})
	return string(b), err
}

func TestReferencePasses(t *testing.T) {
	taskstoptest.Run(t, func(t *testing.T) taskstoptest.Subject {
		r := &reference{tasks: map[string]*task{}}
		return taskstoptest.Subject{
			Stopper: r,
			Create: func(t *testing.T) (toolrt.Scope, string) {
				id := "m" + hex.EncodeToString([]byte(rand.Text())[:16])
				sc := toolrt.Scope{Owner: "owner", Tree: "tree"}
				r.mu.Lock()
				r.tasks[id] = &task{owner: sc.Owner, tree: sc.Tree, status: "active"}
				r.mu.Unlock()
				return sc, id
			},
			End: func(t *testing.T, id string) string {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.tasks[id].status = "expired"
				return "expired"
			},
		}
	})
}
