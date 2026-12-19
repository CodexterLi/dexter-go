package messaging

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
	"uuid"
)

// TestPayloads_FollowTheWireConventions pins the JSON of the example payloads
// to the conventions of the HTTP API. They used to carry camelCase fields,
// integer IDs and amounts as floats, which a payload copied from them would
// have taken along.
func TestPayloads_FollowTheWireConventions(t *testing.T) {
	id := uuid.NewV7()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name    string
		payload any
		want    map[string]any
	}{
		{
			name: "payment success",
			payload: PaymentSuccessData{
				OrderID: id, WalletAddress: "0xabc", TxHash: "0xdef", Amount: "12.50", PaidAt: at,
			},
			want: map[string]any{
				"order_id": id.String(), "wallet_address": "0xabc", "tx_hash": "0xdef",
				"amount": "12.50", "paid_at": "2026-01-02T03:04:05Z",
			},
		},
		{
			name: "withdrawal success",
			payload: WithdrawalSuccessData{
				WithdrawalID: id, WalletAddress: "0xabc", TxHash: "0xdef", Amount: "0.10", WithdrawnAt: at,
			},
			want: map[string]any{
				"withdrawal_id": id.String(), "wallet_address": "0xabc", "tx_hash": "0xdef",
				"amount": "0.10", "withdrawn_at": "2026-01-02T03:04:05Z",
			},
		},
		{
			name:    "common notification",
			payload: CommonNotification{Title: "Maintenance", Message: "Back soon", Level: "info", ExpireAt: &at},
			want: map[string]any{
				"title": "Maintenance", "message": "Back soon", "level": "info", "expire_at": "2026-01-02T03:04:05Z",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.payload)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("Unmarshal(%s) error = %v", raw, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("JSON = %s\nwant fields %v", raw, tt.want)
			}
		})
	}
}
