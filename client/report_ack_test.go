package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"testing"
	"time"
)

const ackTestAppID = 4242

// setupAckTasks replaces the global Tasks map for ackTestAppID with the given
// tasks and restores the previous state when the test ends.
func setupAckTasks(t *testing.T, tasks ...*Task) {
	t.Helper()
	TasksMux.Lock()
	prev, hadPrev := Tasks[ackTestAppID]
	m := make(map[string]*Task)
	for _, task := range tasks {
		task.AppID = ackTestAppID
		m[task.TaskID] = task
	}
	Tasks[ackTestAppID] = m
	TasksMux.Unlock()

	prevLog := BKLog
	BKLog = log.New(io.Discard, "", 0)
	t.Cleanup(func() {
		BKLog = prevLog
		TasksMux.Lock()
		defer TasksMux.Unlock()
		if hadPrev {
			Tasks[ackTestAppID] = prev
		} else {
			delete(Tasks, ackTestAppID)
		}
	})
}

func reportedIDs(tasks []*Task) []string {
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.TaskID)
	}
	sort.Strings(ids)
	return ids
}

func remainingIDs() []string {
	TasksMux.Lock()
	defer TasksMux.Unlock()
	ids := make([]string, 0, len(Tasks[ackTestAppID]))
	for id := range Tasks[ackTestAppID] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func collect(ackIDs *[]string, now time.Time) []*Task {
	TasksMux.Lock()
	defer TasksMux.Unlock()
	return collectReportTasks(ackTestAppID, ackIDs, now)
}

func assertIDs(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}

func TestCollectReportTasksWithoutAckDeletesFinishedOnSend(t *testing.T) {
	setupAckTasks(t,
		&Task{TaskID: "done", Status: "finished"},
		&Task{TaskID: "failed", Status: "error"},
		&Task{TaskID: "running", Status: "created"},
	)

	got := collect(nil, time.Now())

	assertIDs(t, "reported", reportedIDs(got), "done", "failed", "running")
	assertIDs(t, "remaining", remainingIDs(), "running")
}

func TestCollectReportTasksAckModeResendsUntilAcked(t *testing.T) {
	setupAckTasks(t,
		&Task{TaskID: "done", Status: "finished"},
		&Task{TaskID: "running", Status: "created"},
	)
	now := time.Now()
	noAcks := []string{}

	// First report: finished task is sent but kept (response may be lost).
	got := collect(&noAcks, now)
	assertIDs(t, "first report", reportedIDs(got), "done", "running")
	assertIDs(t, "remaining after first", remainingIDs(), "done", "running")

	// Lost response: the add-on acks nothing, so the task is sent again.
	got = collect(&noAcks, now.Add(time.Second))
	assertIDs(t, "second report", reportedIDs(got), "done", "running")

	// Ack arrives: the task is deleted before the response is built.
	acks := []string{"done"}
	got = collect(&acks, now.Add(2*time.Second))
	assertIDs(t, "after ack", reportedIDs(got), "running")
	assertIDs(t, "remaining after ack", remainingIDs(), "running")
}

func TestCollectReportTasksAckIgnoresUnfinishedAndUnknownIDs(t *testing.T) {
	setupAckTasks(t, &Task{TaskID: "running", Status: "created"})
	acks := []string{"running", "unknown"}

	got := collect(&acks, time.Now())

	assertIDs(t, "reported", reportedIDs(got), "running")
	assertIDs(t, "remaining", remainingIDs(), "running")
}

func TestCollectReportTasksDropsTasksNeverAcked(t *testing.T) {
	setupAckTasks(t, &Task{TaskID: "done", Status: "finished"})
	noAcks := []string{}
	start := time.Now()

	// Many reports within the TTL keep the task.
	for i := 0; i < maxUnackedReports+2; i++ {
		collect(&noAcks, start.Add(time.Duration(i)*time.Second))
	}
	assertIDs(t, "remaining within TTL", remainingIDs(), "done")

	// After the TTL (and enough reports) it is sent one last time and dropped.
	got := collect(&noAcks, start.Add(unackedTaskTTL+time.Second))
	assertIDs(t, "last report", reportedIDs(got), "done")
	assertIDs(t, "remaining after TTL", remainingIDs())
}

func TestCollectReportTasksNeedsEnoughReportsBeforeDrop(t *testing.T) {
	setupAckTasks(t, &Task{TaskID: "done", Status: "finished"})
	noAcks := []string{}
	start := time.Now()

	// Sent once, then a long gap (e.g. Blender froze): one more send is not
	// enough to drop it - the add-on must get a fair number of chances.
	collect(&noAcks, start)
	collect(&noAcks, start.Add(unackedTaskTTL+time.Minute))
	assertIDs(t, "remaining", remainingIDs(), "done")
}

func TestReportHandlerAckField(t *testing.T) {
	setupAckTasks(t, &Task{TaskID: "done", Status: "finished"})
	BKLog = log.New(io.Discard, "", 0)
	defer func() { BKLog = log.New(os.Stdout, "⬡  ", log.LstdFlags|log.Lmicroseconds) }()

	post := func(body string) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/report", bytes.NewBufferString(body))
		rr := httptest.NewRecorder()
		reportHandlerDo(rr, req, mockSubscribeNewApp)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rr.Code, rr.Body.String())
		}
		var tasks []Task
		if err := json.Unmarshal(rr.Body.Bytes(), &tasks); err != nil {
			t.Fatalf("bad JSON: %v", err)
		}
		ids := []string{}
		for _, task := range tasks {
			if task.TaskType == "client_status" || task.TaskType == "settings" {
				continue
			}
			ids = append(ids, task.TaskID)
		}
		sort.Strings(ids)
		return ids
	}

	base := `{"app_id": 4242, "addon_version": "3.20.1", "blender_version": "5.0.1"`
	assertIDs(t, "ack-aware report", post(base+`, "ack_task_ids": []}`), "done")
	assertIDs(t, "still kept", remainingIDs(), "done")
	assertIDs(t, "acked report", post(base+`, "ack_task_ids": ["done"]}`))
	assertIDs(t, "removed", remainingIDs())
}
