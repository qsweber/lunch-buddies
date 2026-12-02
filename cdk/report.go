package main

import (
	"fmt"
	"strings"

	"github.com/aws/aws-cdk-go/awscdk/v2/awsevents"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslambda"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsroute53"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsses"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// reportSchedule runs the weekly report every Monday at 15:00 UTC (7 or 8am Pacific).
const reportSchedule = "cron(0 15 ? * MON *)"

// createWeeklyReport emails cfg.ReportTo a table of polls and responses per team every week.
// The email is sent through SES from cfg.ReportFrom, whose domain this stack verifies with
// DKIM records in the hosted zone.
func createWeeklyReport(scope constructs.Construct, projectStackName string, cfg EnvConfig, data *DataResources) *lambdaFunction {
	domain := cfg.ReportFrom[strings.LastIndex(cfg.ReportFrom, "@")+1:]

	identity := awsses.NewCfnEmailIdentity(scope, jsii.String("ReportEmailIdentity"), &awsses.CfnEmailIdentityProps{
		EmailIdentity: jsii.String(domain),
	})
	dkim := [][2]*string{
		{identity.AttrDkimDnsTokenName1(), identity.AttrDkimDnsTokenValue1()},
		{identity.AttrDkimDnsTokenName2(), identity.AttrDkimDnsTokenValue2()},
		{identity.AttrDkimDnsTokenName3(), identity.AttrDkimDnsTokenValue3()},
	}
	for i, record := range dkim {
		awsroute53.NewCfnRecordSet(scope, jsii.String(fmt.Sprintf("ReportDkimRecord%d", i+1)), &awsroute53.CfnRecordSetProps{
			HostedZoneId:    jsii.String(cfg.ZoneID),
			Name:            record[0],
			Type:            jsii.String("CNAME"),
			Ttl:             jsii.String("1800"),
			ResourceRecords: &[]*string{record[1]},
		})
	}
	identityArn := fmt.Sprintf("arn:aws:ses:%s:%s:identity/%s", cfg.Region, cfg.Account, domain)

	role := newRole(scope, "WeeklyReportRole", projectStackName+"-weekly-report-role", "lambda.amazonaws.com", map[string]map[string]interface{}{
		projectStackName + "-weekly-report-policy": policyDocument(
			logStatement,
			statement([]string{"dynamodb:Scan", "dynamodb:GetItem"}, data.TableArn()),
			statement([]string{"ses:SendEmail"}, identityArn),
		),
	})

	fn := newFunction(scope, projectStackName, functionProps{
		ID:   "WeeklyReport",
		Name: "weekly-report",
		Zip:  "weeklyreport.zip",
		Role: role,
		Env: map[string]*string{
			"RECORDS_TABLE": data.Table.Ref(),
			"REPORT_FROM":   jsii.String(cfg.ReportFrom),
			"REPORT_TO":     jsii.String(cfg.ReportTo),
		},
		TimeoutSecs: 300,
	})

	rule := awsevents.NewCfnRule(scope, jsii.String("WeeklyReportSchedule"), &awsevents.CfnRuleProps{
		Name:               jsii.String(projectStackName + "-weekly-report"),
		ScheduleExpression: jsii.String(reportSchedule),
		Targets: []interface{}{
			&awsevents.CfnRule_TargetProperty{Id: jsii.String("weekly-report"), Arn: fn.Function.AttrArn()},
		},
	})
	awslambda.NewCfnPermission(scope, jsii.String("WeeklyReportSchedulePermission"), &awslambda.CfnPermissionProps{
		Action:       jsii.String("lambda:InvokeFunction"),
		FunctionName: fn.Function.Ref(),
		Principal:    jsii.String("events.amazonaws.com"),
		SourceArn:    rule.AttrArn(),
	})

	return fn
}
