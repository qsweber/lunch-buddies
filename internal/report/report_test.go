package report

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/qsweber/lunch-buddies/internal/repositories"
	"github.com/qsweber/lunch-buddies/internal/repositories/memory"
)

type fakeSES struct{ inputs []*sesv2.SendEmailInput }

func (f *fakeSES) SendEmail(_ context.Context, p *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.inputs = append(f.inputs, p)
	return &sesv2.SendEmailOutput{}, nil
}

var now = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

func seed(store *memory.Store) {
	store.Teams["T1"] = repositories.Team{TeamID: "T1", Name: "Acme <Inc>"}
	store.Teams["T2"] = repositories.Team{TeamID: "T2", Name: "Globex"}
	poll := func(id, team, state string, created time.Time) {
		store.Polls[id] = repositories.Poll{CallbackID: id, TeamID: team, State: state, CreatedAt: repositories.At(created)}
	}
	respond := func(pollID, user string, at time.Time) {
		if store.Responses[pollID] == nil {
			store.Responses[pollID] = map[string]repositories.PollResponse{}
		}
		store.Responses[pollID][user] = repositories.PollResponse{CallbackID: pollID, UserID: user, Response: "yes", CreatedAt: repositories.At(at)}
	}
	day := 24 * time.Hour

	poll("a", "T1", repositories.StateComplete, now.Add(-2*day))
	respond("a", "U1", now.Add(-2*day))
	respond("a", "U2", now.Add(-2*day))
	poll("b", "T1", repositories.StateOpen, now.Add(-1*day))
	respond("b", "U1", now.Add(-1*day))
	poll("rejected", "T1", repositories.StateRejected, now.Add(-1*day))

	// Created before the window, but answered inside it: the response still counts.
	poll("old", "T2", repositories.StateComplete, now.Add(-7*day-time.Hour))
	respond("old", "U9", now.Add(-7*day+time.Hour))
	respond("old", "U8", now.Add(-8*day))

	// Team with only out-of-window activity: no row.
	store.Teams["T3"] = repositories.Team{TeamID: "T3", Name: "Initech"}
	poll("ancient", "T3", repositories.StateComplete, now.Add(-30*day))
}

func deps(store *memory.Store, ses SESAPI) Deps {
	return Deps{
		Activity: store, Polls: store, Teams: store, SES: ses,
		From: "reports@example.com", To: []string{"me@example.com"},
		Now: func() time.Time { return now },
	}
}

func TestBuild(t *testing.T) {
	store := memory.New()
	seed(store)
	r, err := deps(store, nil).Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Row{
		{TeamID: "T1", TeamName: "Acme <Inc>", Polls: 2, Responses: 3},
		{TeamID: "T2", TeamName: "Globex", Polls: 0, Responses: 1},
	}
	if len(r.Rows) != len(want) {
		t.Fatalf("rows = %+v, want %+v", r.Rows, want)
	}
	for i := range want {
		if r.Rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, r.Rows[i], want[i])
		}
	}
	if r.Totals.Polls != 2 || r.Totals.Responses != 4 {
		t.Errorf("totals = %+v", r.Totals)
	}
	if !r.Since.Equal(now.Add(-Period)) {
		t.Errorf("since = %v", r.Since)
	}
}

func TestSendEmailsHTMLAndTextTables(t *testing.T) {
	store := memory.New()
	seed(store)
	ses := &fakeSES{}
	if err := deps(store, ses).Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ses.inputs) != 1 {
		t.Fatalf("sent %d emails", len(ses.inputs))
	}
	in := ses.inputs[0]
	if aws.ToString(in.FromEmailAddress) != "reports@example.com" || in.Destination.ToAddresses[0] != "me@example.com" {
		t.Errorf("from/to = %v %v", aws.ToString(in.FromEmailAddress), in.Destination.ToAddresses)
	}
	msg := in.Content.Simple
	if got := aws.ToString(msg.Subject.Data); got != "Lunch Buddies weekly report: Nov 30, 2026 – Dec 7, 2026" {
		t.Errorf("subject = %q", got)
	}
	html := aws.ToString(msg.Body.Html.Data)
	for _, s := range []string{"<table", "Acme &lt;Inc&gt;", "Globex", "Total"} {
		if !strings.Contains(html, s) {
			t.Errorf("html missing %q:\n%s", s, html)
		}
	}
	text := aws.ToString(msg.Body.Text.Data)
	for _, s := range []string{
		"Team         Polls  Responses",
		"Acme <Inc>       2          3",
		"Globex           0          1",
		"Total            2          4",
	} {
		if !strings.Contains(text, s) {
			t.Errorf("text missing %q:\n%s", s, text)
		}
	}
}

func TestEmptyWeek(t *testing.T) {
	ses := &fakeSES{}
	if err := deps(memory.New(), ses).Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	body := ses.inputs[0].Content.Simple.Body
	if !strings.Contains(aws.ToString(body.Html.Data), "No polls or responses this week.") ||
		!strings.Contains(aws.ToString(body.Text.Data), "No polls or responses this week.") {
		t.Error("empty report should say there was no activity")
	}
}
