package repositories

import (
	"context"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ScanAPI is the subset of the DynamoDB client the activity report needs. It's separate from
// DynamoDBAPI because only the weekly report Lambda may scan the table.
type ScanAPI interface {
	Scan(ctx context.Context, params *dynamodb.ScanInput, optFns ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
}

// Activity is every poll and response created in a time window.
type Activity struct {
	Polls     []Poll
	Responses []PollResponse
}

type ActivityRepository interface {
	// ListActivitySince returns the polls and responses created at or after since.
	ListActivitySince(ctx context.Context, since time.Time) (*Activity, error)
}

type ActivityRepositoryImpl struct {
	tableName string
	client    ScanAPI
}

func NewActivityRepository(tableName string, client ScanAPI) ActivityRepository {
	return &ActivityRepositoryImpl{tableName: tableName, client: client}
}

// ListActivitySince scans the whole table: polls are keyed by callback ID and there is no
// index by time. That's fine for a weekly job on a small, on-demand table; add a GSI if the
// table grows large enough for the scan to matter.
func (r *ActivityRepositoryImpl) ListActivitySince(ctx context.Context, since time.Time) (*Activity, error) {
	result := &Activity{}
	input := &dynamodb.ScanInput{
		TableName:        aws.String(r.tableName),
		FilterExpression: aws.String("(sk = :poll OR begins_with(sk, :response)) AND created_at >= :since"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":poll":     s(PollSortKey),
			":response": s(responseSKPrefix),
			":since":    ts(since),
		},
	}
	for {
		out, err := r.client.Scan(ctx, input)
		if err != nil {
			return nil, err
		}
		for _, item := range out.Items {
			sk, _ := item[SortKeyAttribute].(*types.AttributeValueMemberS)
			switch {
			case sk == nil:
			case sk.Value == PollSortKey:
				var p Poll
				if err := attributevalue.UnmarshalMap(item, &p); err != nil {
					return nil, err
				}
				result.Polls = append(result.Polls, p)
			case strings.HasPrefix(sk.Value, responseSKPrefix):
				var v PollResponse
				if err := attributevalue.UnmarshalMap(item, &v); err != nil {
					return nil, err
				}
				result.Responses = append(result.Responses, v)
			}
		}
		if len(out.LastEvaluatedKey) == 0 {
			return result, nil
		}
		input.ExclusiveStartKey = out.LastEvaluatedKey
	}
}
