// Command weeklyreport emails the weekly usage report (polls and responses per team). An
// EventBridge schedule invokes it; see report.Deps.Send.
package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/qsweber/lunch-buddies/internal/report"
	"github.com/qsweber/lunch-buddies/internal/repositories"
)

func main() {
	cfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("failed to load AWS config: %v", err)
	}
	table, from, to := os.Getenv("RECORDS_TABLE"), os.Getenv("REPORT_FROM"), os.Getenv("REPORT_TO")
	if table == "" || from == "" || to == "" {
		log.Fatal("RECORDS_TABLE, REPORT_FROM and REPORT_TO must be set")
	}
	db := dynamodb.NewFromConfig(cfg)
	repos := repositories.New(table, db)
	deps := report.Deps{
		Activity: repositories.NewActivityRepository(table, db),
		Polls:    repos.Polls,
		Teams:    repos.Teams,
		SES:      sesv2.NewFromConfig(cfg),
		From:     from,
		To:       strings.Split(to, ","),
		Now:      time.Now,
	}
	lambda.Start(func(ctx context.Context) error {
		// Log the failure: a returned error isn't written to the function's logs, and the
		// stack's errors alarm only sees what's logged.
		err := deps.Send(ctx)
		if err != nil {
			slog.Error("weekly report failed", "error", err)
		}
		return err
	})
}
