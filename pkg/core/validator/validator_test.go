package validator

import (
	"errors"
	"testing"

	"github.com/gin-gonic/gin/binding"
)

type bodyRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"`
	Name          string `json:"name,omitempty" binding:"required,min=3"`
}

type queryRequest struct {
	PageSize int `form:"page_size" binding:"min=1"`
}

type pathRequest struct {
	ID string `uri:"id" binding:"required"`
}

type untaggedRequest struct {
	Nickname string `binding:"required"`
}

// TestFormatValidationError_NamesFieldsAsTheClientSentThem is a regression
// test: messages used the lower-cased Go field name ("walletaddress is
// required"), which matches nothing in the request the client sent.
func TestFormatValidationError_NamesFieldsAsTheClientSentThem(t *testing.T) {
	Init()

	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"json body, several fields", &bodyRequest{}, "wallet_address is required; name is required"},
		{"json body, failed rule", &bodyRequest{WalletAddress: "0x1", Name: "ab"}, "wallet_address is invalid; name must be at least 3 characters"},
		{"query string", &queryRequest{PageSize: 0}, "page_size must be at least 1 characters"},
		{"path parameter", &pathRequest{}, "id is required"},
		{"no tag falls back to the Go field name", &untaggedRequest{}, "nickname is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := binding.Validator.ValidateStruct(tt.input)
			if err == nil {
				t.Fatal("ValidateStruct() returned no error")
			}
			if got := FormatValidationError(err); got != tt.want {
				t.Errorf("FormatValidationError() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatValidationError_PassesOtherErrorsThrough(t *testing.T) {
	err := errors.New("unexpected end of JSON input")

	if got := FormatValidationError(err); got != err.Error() {
		t.Errorf("FormatValidationError() = %q, want %q", got, err.Error())
	}
}
