package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type fakeScan struct {
	inputs  []dynamodb.ScanInput
	outputs []*dynamodb.ScanOutput
}

func (f *fakeScan) Scan(_ context.Context, p *dynamodb.ScanInput, _ ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	f.inputs = append(f.inputs, *p)
	out := f.outputs[0]
	f.outputs = f.outputs[1:]
	return out, nil
}

func TestListActivitySincePagesAndSplitsItems(t *testing.T) {
	item := func(sk string, extra map[string]types.AttributeValue) map[string]types.AttributeValue {
		m := map[string]types.AttributeValue{"pk": s("POLL#p1"), "sk": s(sk), "callback_id": s("p1"), "created_at": s("2026-12-01T00:00:00.000Z")}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	lastKey := map[string]types.AttributeValue{"pk": s("POLL#p1"), "sk": s("POLL")}
	fake := &fakeScan{outputs: []*dynamodb.ScanOutput{
		{Items: []map[string]types.AttributeValue{item(PollSortKey, map[string]types.AttributeValue{"team_id": s("T1"), "state": s(StateOpen)})}, LastEvaluatedKey: lastKey},
		{Items: []map[string]types.AttributeValue{item(ResponseSortKey("U1"), map[string]types.AttributeValue{"user_id": s("U1")})}},
	}}

	since := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	a, err := NewActivityRepository(testTable, fake).ListActivitySince(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Polls) != 1 || a.Polls[0].TeamID != "T1" || len(a.Responses) != 1 || a.Responses[0].UserID != "U1" {
		t.Fatalf("activity = %+v", a)
	}
	if len(fake.inputs) != 2 || fake.inputs[1].ExclusiveStartKey == nil {
		t.Fatalf("expected two pages, got %d inputs", len(fake.inputs))
	}
	in := fake.inputs[0]
	if aws.ToString(in.TableName) != testTable {
		t.Errorf("table = %s", aws.ToString(in.TableName))
	}
	if got := in.ExpressionAttributeValues[":since"].(*types.AttributeValueMemberS).Value; got != "2026-11-30T00:00:00.000Z" {
		t.Errorf(":since = %s", got)
	}
}
