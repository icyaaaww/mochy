package tool

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Stopper is the toolrt.TaskStopper TaskStop hands a monitor's id to.
type Stopper struct{ Svc *app.Service }

// stopBody is TaskStop's result for a monitor, the shape its result has
// for any task other than a stopped command.
type stopBody struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`
	Status string `json:"status"`
}

// StopTask cancels the monitor id of sc's owner and tree. A monitor that
// had ended answers its own end. Another owner's or tree's monitor, or
// none, is toolrt.ErrTaskNotFound, without saying which.
func (s Stopper) StopTask(ctx context.Context, sc toolrt.Scope, id string) (string, error) {
	m, err := s.Svc.Stop(ctx, domain.Reach{Owner: sc.Owner, Tree: sc.Tree}, domain.ID(id))
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("%w: %s", toolrt.ErrTaskNotFound, id)
	}
	if err != nil {
		return "", err
	}
	return jsonText(stopBody{ID: string(m.ID), Tool: toolsdomain.ToolMonitor, Status: m.Status()})
}
