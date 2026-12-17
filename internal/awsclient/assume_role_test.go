package awsclient

import (
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/assert"
)

func TestApplyAssumeRoleConfig(t *testing.T) {
	t.Run("defaults session name when omitted", func(t *testing.T) {
		var opts stscreds.AssumeRoleOptions
		applyAssumeRoleConfig(Config{RoleARN: "arn:aws:iam::123456789012:role/Test"}, &opts)
		assert.Equal(t, "terraform-ebhelper", opts.RoleSessionName)
		assert.Nil(t, opts.ExternalID)
	})

	t.Run("wires custom session name and external ID", func(t *testing.T) {
		var opts stscreds.AssumeRoleOptions
		applyAssumeRoleConfig(Config{
			RoleARN:     "arn:aws:iam::123456789012:role/Test",
			SessionName: "my-session",
			ExternalID:  "ext-123",
		}, &opts)
		assert.Equal(t, "my-session", opts.RoleSessionName)
		assert.Equal(t, "ext-123", aws.ToString(opts.ExternalID))
	})
}

func TestIsASGNotFound(t *testing.T) {
	assert.False(t, IsASGNotFound(nil))
	assert.False(t, IsASGNotFound(fmt.Errorf("AccessDenied")))
	assert.True(t, IsASGNotFound(&smithy.GenericAPIError{
		Code:    "ValidationError",
		Message: "AutoScalingGroup name not found - null",
	}))
	assert.True(t, IsASGNotFound(fmt.Errorf("ValidationError: AutoScalingGroup name not found")))
}
