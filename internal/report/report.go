// Package report builds and emails the weekly usage report: one row per team with the
// number of polls it ran and the number of responses those polls got.
package report

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/qsweber/lunch-buddies/internal/repositories"
)

// Period is how far back each report looks.
const Period = 7 * 24 * time.Hour

// Row is one team's line in the report.
type Row struct {
	TeamID    string
	TeamName  string
	Polls     int
	Responses int
}

// Report is the data behind one email.
type Report struct {
	Since, Until time.Time
	Rows         []Row
	Totals       Row
}

// SESAPI is the subset of the SES v2 client used to send the report.
type SESAPI interface {
	SendEmail(ctx context.Context, params *sesv2.SendEmailInput, optFns ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

type Deps struct {
	Activity repositories.ActivityRepository
	Polls    repositories.PollsRepository
	Teams    repositories.TeamsRepository
	SES      SESAPI
	From     string
	To       []string
	Now      func() time.Time
}

// counted reports whether a poll counts as "run": it was opened. REQUESTED polls are still
// being set up or failed before opening, and REJECTED ones never reached anyone.
func counted(p repositories.Poll) bool {
	return p.State != repositories.StateRequested && p.State != repositories.StateRejected
}

// Build gathers the polls created and responses recorded in the Period before now. A response
// is credited to its poll's team, even when the poll itself was created before the window.
func (d Deps) Build(ctx context.Context) (*Report, error) {
	until := d.Now().UTC()
	since := until.Add(-Period)
	activity, err := d.Activity.ListActivitySince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("listing activity: %w", err)
	}

	rows := map[string]*Row{}
	row := func(teamID string) *Row {
		if rows[teamID] == nil {
			rows[teamID] = &Row{TeamID: teamID}
		}
		return rows[teamID]
	}

	teamOfPoll := map[string]string{}
	for _, p := range activity.Polls {
		teamOfPoll[p.CallbackID] = p.TeamID
		if counted(p) {
			row(p.TeamID).Polls++
		}
	}
	for _, r := range activity.Responses {
		teamID, ok := teamOfPoll[r.CallbackID]
		if !ok {
			p, err := d.Polls.GetPoll(ctx, r.CallbackID)
			if err != nil {
				return nil, fmt.Errorf("loading poll %s: %w", r.CallbackID, err)
			}
			if p != nil {
				teamID = p.TeamID
			}
			teamOfPoll[r.CallbackID] = teamID
		}
		if teamID != "" {
			row(teamID).Responses++
		}
	}

	report := &Report{Since: since, Until: until, Totals: Row{TeamName: "Total"}}
	for teamID, r := range rows {
		team, err := d.Teams.GetTeam(ctx, teamID)
		if err != nil {
			return nil, fmt.Errorf("loading team %s: %w", teamID, err)
		}
		r.TeamName = teamID
		if team != nil && team.Name != "" {
			r.TeamName = team.Name
		}
		report.Rows = append(report.Rows, *r)
		report.Totals.Polls += r.Polls
		report.Totals.Responses += r.Responses
	}
	sort.Slice(report.Rows, func(i, j int) bool {
		a, b := report.Rows[i], report.Rows[j]
		if a.Polls != b.Polls {
			return a.Polls > b.Polls
		}
		if a.Responses != b.Responses {
			return a.Responses > b.Responses
		}
		return strings.ToLower(a.TeamName) < strings.ToLower(b.TeamName)
	})
	return report, nil
}

const dateLayout = "Jan 2, 2006"

func (r *Report) Subject() string {
	return fmt.Sprintf("Lunch Buddies weekly report: %s – %s", r.Since.Format(dateLayout), r.Until.Format(dateLayout))
}

var htmlTemplate = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html><body style="font-family: -apple-system, Helvetica, Arial, sans-serif; color: #222;">
<h2 style="margin-bottom: 4px;">Lunch Buddies weekly report</h2>
<p style="margin-top: 0; color: #666;">{{.Since.Format "Mon Jan 2, 2006 15:04 MST"}} to {{.Until.Format "Mon Jan 2, 2006 15:04 MST"}}</p>
{{if .Rows}}
<table cellpadding="6" cellspacing="0" style="border-collapse: collapse; border: 1px solid #ccc;">
<thead><tr style="background: #f2f2f2;">
<th align="left" style="border: 1px solid #ccc;">Team</th>
<th align="right" style="border: 1px solid #ccc;">Polls</th>
<th align="right" style="border: 1px solid #ccc;">Responses</th>
</tr></thead>
<tbody>
{{range .Rows}}<tr>
<td style="border: 1px solid #ccc;">{{.TeamName}}</td>
<td align="right" style="border: 1px solid #ccc;">{{.Polls}}</td>
<td align="right" style="border: 1px solid #ccc;">{{.Responses}}</td>
</tr>
{{end}}</tbody>
<tfoot><tr style="font-weight: bold; background: #f2f2f2;">
<td style="border: 1px solid #ccc;">{{.Totals.TeamName}}</td>
<td align="right" style="border: 1px solid #ccc;">{{.Totals.Polls}}</td>
<td align="right" style="border: 1px solid #ccc;">{{.Totals.Responses}}</td>
</tr></tfoot>
</table>
{{else}}
<p>No polls or responses this week.</p>
{{end}}
</body></html>
`))

// HTML renders the report as an HTML table.
func (r *Report) HTML() (string, error) {
	var b bytes.Buffer
	if err := htmlTemplate.Execute(&b, r); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Text renders the report as a plain-text table, for mail clients that don't show HTML.
func (r *Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Lunch Buddies weekly report\n%s to %s\n\n", r.Since.Format(time.RFC1123), r.Until.Format(time.RFC1123))
	if len(r.Rows) == 0 {
		b.WriteString("No polls or responses this week.\n")
		return b.String()
	}
	width := len("Team")
	for _, row := range append(r.Rows, r.Totals) {
		width = max(width, len(row.TeamName))
	}
	line := func(name, polls, responses string) {
		fmt.Fprintf(&b, "%-*s  %6s  %9s\n", width, name, polls, responses)
	}
	line("Team", "Polls", "Responses")
	line(strings.Repeat("-", width), "------", "---------")
	for _, row := range r.Rows {
		line(row.TeamName, fmt.Sprint(row.Polls), fmt.Sprint(row.Responses))
	}
	line(strings.Repeat("-", width), "------", "---------")
	line(r.Totals.TeamName, fmt.Sprint(r.Totals.Polls), fmt.Sprint(r.Totals.Responses))
	return b.String()
}

// Send builds the report and emails it.
func (d Deps) Send(ctx context.Context) error {
	report, err := d.Build(ctx)
	if err != nil {
		return err
	}
	html, err := report.HTML()
	if err != nil {
		return fmt.Errorf("rendering report: %w", err)
	}
	content := func(v string) *types.Content {
		return &types.Content{Data: aws.String(v), Charset: aws.String("UTF-8")}
	}
	_, err = d.SES.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(d.From),
		Destination:      &types.Destination{ToAddresses: d.To},
		Content: &types.EmailContent{Simple: &types.Message{
			Subject: content(report.Subject()),
			Body:    &types.Body{Html: content(html), Text: content(report.Text())},
		}},
	})
	if err != nil {
		return fmt.Errorf("sending report: %w", err)
	}
	return nil
}
