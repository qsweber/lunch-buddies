package main

import (
	"github.com/aws/aws-cdk-go/awscdk/v2/awscloudwatch"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsevents"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssns"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// errorLogPattern is a CloudWatch Logs filter pattern (any term) for a failure in a Lambda's
// logs: the level slog's default handler writes for slog.Error ("... ERROR msg key=value"),
// Go's panic output, and the lines the Lambda platform writes when an invocation or init
// times out, crashes or runs out of memory, which never reach the function's own logging.
const errorLogPattern = `?ERROR ?panic ?"Task timed out" ?"Runtime.ExitError" ?"Status: error" ?"Status: timeout"`

// createAlarms sends to one SNS topic when a workflow execution fails or any of the functions
// logs a failure.
//
// It's one alarm per stack, because CloudWatch charges per metric an alarm watches (metric
// math included), while metric filters are free: every function's log group feeds the same
// metric. That covers more than per-function alarms on AWS/Lambda Errors did. The API
// handler and the stream router log the errors they handle (a 5xx, a record they retry before
// it reaches the dead-letter queue) without failing the invocation. The trade-off: while the
// alarm is already in ALARM, a failure in another function doesn't notify again; read the
// log groups to see which function failed.
func createAlarms(scope constructs.Construct, projectStackName string, cfg EnvConfig, wf *WorkflowResources, functions []*lambdaFunction) awssns.CfnTopic {
	topic := awssns.NewCfnTopic(scope, jsii.String("AlarmsTopic"), &awssns.CfnTopicProps{
		TopicName: jsii.String(projectStackName + "-alarms"),
	})
	if cfg.AlertEmail != "" {
		awssns.NewCfnSubscription(scope, jsii.String("AlarmsEmail"), &awssns.CfnSubscriptionProps{
			TopicArn: topic.Ref(),
			Protocol: jsii.String("email"),
			Endpoint: jsii.String(cfg.AlertEmail),
		})
	}

	awssns.NewCfnTopicPolicy(scope, jsii.String("AlarmsTopicPolicy"), &awssns.CfnTopicPolicyProps{
		Topics: jsii.Strings(*topic.Ref()),
		PolicyDocument: policyDocument(map[string]interface{}{
			"Effect":    "Allow",
			"Principal": map[string]interface{}{"Service": []interface{}{"events.amazonaws.com", "cloudwatch.amazonaws.com"}},
			"Action":    "sns:Publish",
			"Resource":  *topic.Ref(),
		}),
	})

	awsevents.NewCfnRule(scope, jsii.String("WorkflowFailedRule"), &awsevents.CfnRuleProps{
		Name: jsii.String(projectStackName + "-workflow-failed"),
		EventPattern: map[string]interface{}{
			"source":      []interface{}{"aws.states"},
			"detail-type": []interface{}{"Step Functions Execution Status Change"},
			"detail": map[string]interface{}{
				"status":          []interface{}{"FAILED", "TIMED_OUT", "ABORTED"},
				"stateMachineArn": []interface{}{*wf.StartPoll.AttrArn(), *wf.ClosePoll.AttrArn()},
			},
		},
		Targets: []interface{}{
			&awsevents.CfnRule_TargetProperty{Id: jsii.String("alarms"), Arn: topic.Ref()},
		},
	})

	// A different metric name per stack, since both stacks share the namespace.
	metricName := projectStackName + "-errors"
	for _, fn := range functions {
		filter := awslogs.NewCfnMetricFilter(scope, jsii.String(fn.ID+"ErrorLogMetricFilter"), &awslogs.CfnMetricFilterProps{
			LogGroupName:  fn.LogGroup.Ref(),
			FilterPattern: jsii.String(errorLogPattern),
			MetricTransformations: []interface{}{&awslogs.CfnMetricFilter_MetricTransformationProperty{
				MetricNamespace: jsii.String(logMetricNamespace),
				MetricName:      jsii.String(metricName),
				MetricValue:     jsii.String("1"),
			}},
		})
		filter.AddDependency(fn.LogGroup)
	}

	awscloudwatch.NewCfnAlarm(scope, jsii.String("ErrorsAlarm"), &awscloudwatch.CfnAlarmProps{
		AlarmName:          jsii.String(projectStackName + "-errors"),
		AlarmDescription:   jsii.String("A Lambda in " + projectStackName + " logged an error, timed out or crashed. Check its log group."),
		Namespace:          jsii.String(logMetricNamespace),
		MetricName:         jsii.String(metricName),
		Statistic:          jsii.String("Sum"),
		Period:             jsii.Number(300),
		EvaluationPeriods:  jsii.Number(1),
		Threshold:          jsii.Number(0),
		ComparisonOperator: jsii.String("GreaterThanThreshold"),
		TreatMissingData:   jsii.String("notBreaching"),
		AlarmActions:       &[]interface{}{topic.Ref()},
	})

	return topic
}

// logMetricNamespace holds the metrics made from log filters.
const logMetricNamespace = "LunchBuddies"
