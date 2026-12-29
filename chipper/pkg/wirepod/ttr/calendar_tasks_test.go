package wirepod_ttr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeCalendarTask(t *testing.T) {
	cases := map[string]string{
		"Add a task to water plants.": "add task water plants",
		"create task buy milk":        "add task buy milk",
		"what are my tasks?":          "list my tasks",
		"add task":                    "",
	}
	for input, want := range cases {
		got, ok := normalizeCalendarTask(input)
		if !ok || got != want {
			t.Errorf("%q got %q, matched=%v", input, got, ok)
		}
	}
	for _, input := range []string{"remind me to stretch in ten minutes", "set a timer for ten minutes", "what is the weather"} {
		if _, ok := normalizeCalendarTask(input); ok {
			t.Errorf("unexpected task match: %q", input)
		}
	}
}

func TestQueryCalendarTask(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Method != http.MethodPost {
			t.Error("missing auth or wrong method")
		}
		fmt.Fprint(w, `{"task":{"title":"water plants","due_at":"2026-12-29T12:00:00Z"},"notification_scheduled":true}`)
	}))
	defer server.Close()
	got, err := queryCalendarTask(context.Background(), server.Client(), server.URL, "test-token", "robot-a", "request-123", "add task water plants in ten minutes")
	if err != nil || got != "Calendar task saved with a reminder." || calls != 1 {
		t.Fatalf("got=%q err=%v calls=%d", got, err, calls)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"conflict"}`)
	})
	got, err = queryCalendarTask(context.Background(), server.Client(), server.URL, "test-token", "robot-a", "request-123", "add task water plants")
	if err != nil || !strings.Contains(got, "check your task list") {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestQueryCalendarTaskListFiltersTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"action":"list","tasks":[{"title":"private task","target":"robot-b"},{"title":"water plants","target":"robot-a"}]}`)
	}))
	defer server.Close()
	got, err := queryCalendarTask(context.Background(), server.Client(), server.URL, "test-token", "robot-a", "request-123", "list my tasks")
	if err != nil || got != "Your open calendar tasks are: water plants." {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestNormalizeCalendarReminder(t *testing.T) {
	cases := map[string]string{
		"remind me to Water the plants in ten minutes":  "remind me to Water the plants in ten minutes",
		"Remind me in ten minutes to Water the plants.": "remind me to Water the plants in ten minutes",
		"Remind me about Milk in two hours":             "remind me to Milk in two hours",
		"remind to Take a break in an hour":             "remind me to Take a break in an hour",
		"remind in two hours to Leave":                  "remind me to Leave in two hours",
		"remind about Milk in an hour":                  "remind me to Milk in an hour",
		"remind":                                        "",
		"list my reminders":                             "list my reminders",
	}
	for phrase, want := range cases {
		got, matched := normalizeCalendarReminder(phrase)
		if !matched || got != want {
			t.Errorf("%q: matched=%v, got %q, want %q", phrase, matched, got, want)
		}
	}
	if _, matched := normalizeCalendarReminder("set an alarm for seven"); matched {
		t.Fatal("calendar reminder matching claimed an alarm")
	}
}
