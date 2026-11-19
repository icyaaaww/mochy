package loop

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/agui"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
)

// A TaskNotice's delivered node tells the client it is not user input.
func TestNoticeNodeDisplay(t *testing.T) {
	it, _, err := inboxdomain.NewItem("i", "b", "o", inboxdomain.TaskNotice, inboxdomain.Queued,
		inboxdomain.Content{Text: "done", Notice: toolsapp.TaskNotice("x1", execdomain.Completed)}, "x1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ns, err := DeliveredNodes("r1", "m1", []inboxdomain.Item{it})
	if err != nil {
		t.Fatal(err)
	}
	n := ns[0]
	if !wire.IsNotice(n.Display) {
		t.Fatal("a delivered notice does not read as a notice, so Turn would count it")
	}
	if string(n.Display) != `{"system_reminder":{"output":"done","status":"completed","task_id":"x1","type":"background_task"}}` {
		t.Fatalf("display %s", n.Display)
	}
	if e := inboxapp.StreamEntry(it); e.Kind != agui.InboxTaskNotification {
		t.Fatalf("entry kind %s", e.Kind)
	}
}
