package main

import (
	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"
)

// EnvConfig holds the per-stack (dev/prod) settings.
type EnvConfig struct {
	Env     string
	Account string
	Region  string

	// Route53 hosted zone that ApiDomainName lives in.
	ZoneID string
	// Custom domain for the HTTP API. The Slack app's request URLs point here, so the
	// infrastructure behind it can change without reconfiguring Slack.
	ApiDomainName string

	// ParameterPrefix is the SSM Parameter Store path holding this stack's Slack settings,
	// one String parameter per key (see README "Deploy"). They must exist before a deploy.
	ParameterPrefix string

	// AlertEmail, if set, is subscribed to the alarms topic.
	AlertEmail string

	// ReportTo, if set, gets the weekly usage report (comma-separated addresses), sent from
	// ReportFrom. The stack verifies ReportFrom's domain in SES, so each stack in the account
	// needs its own sending domain.
	ReportTo   string
	ReportFrom string
}

func main() {
	app := awscdk.NewApp(nil)

	account := "120356305272"
	region := "us-west-2"
	zoneID := "Z06652991WJMIVK3Y60MY" // lunchbuddiesapp.com

	NewLunchBuddiesStack(app, "lunch-buddies-dev", EnvConfig{
		Env:             "dev",
		Account:         account,
		Region:          region,
		ZoneID:          zoneID,
		ApiDomainName:   "dev-api.lunchbuddiesapp.com",
		ParameterPrefix: "/lunch-buddies/dev",
		AlertEmail:      "alerts@dev.lunchbuddiesapp.com",
		ReportTo:        "alerts@dev.lunchbuddiesapp.com",
		ReportFrom:      "reports@dev.lunchbuddiesapp.com",
	}, &awscdk.StackProps{
		Env: &awscdk.Environment{Account: jsii.String(account), Region: jsii.String(region)},
	})

	NewLunchBuddiesStack(app, "lunch-buddies-prod", EnvConfig{
		Env:             "prod",
		Account:         account,
		Region:          region,
		ZoneID:          zoneID,
		ApiDomainName:   "api.lunchbuddiesapp.com",
		ParameterPrefix: "/lunch-buddies/prod",
		AlertEmail:      "alerts@lunchbuddiesapp.com",
		ReportTo:        "alerts@lunchbuddiesapp.com",
		ReportFrom:      "reports@lunchbuddiesapp.com",
	}, &awscdk.StackProps{
		Env: &awscdk.Environment{Account: jsii.String(account), Region: jsii.String(region)},
	})

	app.Synth(nil)
}
