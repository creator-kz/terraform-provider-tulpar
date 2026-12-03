// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Task is a task of the API (/tasks/{id}): EVI's task a change started, or the console's job.
type Task struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Error   string `json:"error"`
	Node    string `json:"node"`
	Cluster string `json:"cluster"`
	Object  string `json:"object"`
	UPID    string `json:"upid"`
}

// Running: the task has not ended.
func (t *Task) Running() bool {
	switch strings.ToLower(t.State) {
	case "", "running", "queued", "pending", "waiting":
		return true
	}
	return false
}

// Succeeded: the task ended well.
func (t *Task) Succeeded() bool {
	switch strings.ToLower(t.State) {
	case "succeeded", "done", "ok", "finished":
		return true
	}
	return false
}

// TaskError is a task that ended otherwise than well: its state, error and the tail of its log.
type TaskError struct {
	Task *Task
	Log  string
}

func (e *TaskError) Error() string {
	text := fmt.Sprintf("task %s (%s) ended %s", e.Task.ID, e.Task.Title, e.Task.State)
	if e.Task.Error != "" {
		text += ": " + e.Task.Error
	}
	if e.Log != "" {
		text += "\n--- the end of its log ---\n" + e.Log
	}
	return text
}

// taskPath is the path of a task below /api/v1 from a Location (absolute or not).
func taskPath(location string) (string, error) {
	u, err := url.Parse(location)
	if err != nil || u.Path == "" {
		return "", fmt.Errorf("tulpar API: a task's address %q", location)
	}
	p := u.Path
	if i := strings.Index(p, "/api/v1/"); i >= 0 {
		p = p[i+len("/api/v1"):]
	}
	if !strings.HasPrefix(p, "/tasks/") {
		return "", fmt.Errorf("tulpar API: a task's address %q", location)
	}
	return p, nil
}

// Wait polls the task at location until it ends: a task ended otherwise than well is a *TaskError with its log's
// tail.
func (c *Client) Wait(ctx context.Context, location string) (*Task, error) {
	path, err := taskPath(location)
	if err != nil {
		return nil, err
	}
	pause := time.Second
	for {
		resp, err := c.Do(ctx, Request{Path: path})
		if err != nil {
			return nil, err
		}
		var t Task
		if err := resp.JSON(&t); err != nil {
			return nil, fmt.Errorf("tulpar API GET %s: %w", path, err)
		}
		if !t.Running() {
			if t.Succeeded() {
				return &t, nil
			}
			return &t, &TaskError{Task: &t, Log: c.logTail(ctx, path, 20)}
		}
		if err := c.sleep(ctx, pause); err != nil {
			return nil, err
		}
		pause = min(pause*2, 5*time.Second)
	}
}

// logTail is the last n lines of a task's log ("" when it cannot be read).
func (c *Client) logTail(ctx context.Context, path string, n int) string {
	resp, err := c.Do(ctx, Request{Path: path + "/log", Query: url.Values{"max_bytes": {"262144"}}})
	if err != nil || resp.Status != http.StatusOK {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(resp.Body), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Change makes a change and, when it started a task (202 and its Location), waits for the task.
func (c *Client) Change(ctx context.Context, req Request) (*Response, *Task, error) {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	if resp.Status == http.StatusAccepted && resp.Location != "" {
		t, err := c.Wait(ctx, resp.Location)
		return resp, t, err
	}
	return resp, nil, nil
}
