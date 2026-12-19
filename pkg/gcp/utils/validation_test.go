package utils_test

import (
	"errors"
	"testing"

	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

func TestValidateLabelSelector(t *testing.T) {
	tests := []struct {
		name    string
		ls      *metaV1.LabelSelector
		wantErr error
	}{
		{name: "nil", ls: nil},
		{name: "empty", ls: &metaV1.LabelSelector{}},
		{name: "matchLabels", ls: &metaV1.LabelSelector{MatchLabels: map[string]string{"a": "b"}}},
		{
			name: "matchExpressions",
			ls: &metaV1.LabelSelector{MatchExpressions: []metaV1.LabelSelectorRequirement{
				{Key: "a", Operator: metaV1.LabelSelectorOpExists},
			}},
			wantErr: utils.ErrMatchExpressionsUnsupported,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := utils.ValidateLabelSelector(tt.ls); !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateMIGSelection(t *testing.T) {
	matchLabels := &metaV1.LabelSelector{MatchLabels: map[string]string{"a": "b"}}
	tests := []struct {
		name    string
		names   []string
		ls      *metaV1.LabelSelector
		wantErr error
	}{
		{name: "names only", names: []string{"mig"}},
		{name: "matchLabels only", ls: matchLabels},
		{name: "both", names: []string{"mig"}, ls: matchLabels, wantErr: utils.ErrNamesAndLabelSelector},
		{name: "neither", wantErr: utils.ErrMIGSelectionRequired},
		{name: "empty selector", ls: &metaV1.LabelSelector{}, wantErr: utils.ErrMIGSelectionRequired},
		{
			name: "matchExpressions only",
			ls: &metaV1.LabelSelector{MatchExpressions: []metaV1.LabelSelectorRequirement{
				{Key: "a", Operator: metaV1.LabelSelectorOpExists},
			}},
			wantErr: utils.ErrMatchExpressionsUnsupported,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := utils.ValidateMIGSelection(tt.names, tt.ls); !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}
