package store

import (
	"errors"
	"testing"
)

func TestBalanceDelta(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		txType  string
		amount  int64
		want    int64
		wantErr bool
	}{
		{name: "credit", txType: TransactionTypeCredit, amount: 500, want: 500},
		{name: "debit", txType: TransactionTypeDebit, amount: 250, want: -250},
		{name: "zero amount", txType: TransactionTypeCredit, amount: 0, wantErr: true},
		{name: "negative amount", txType: TransactionTypeDebit, amount: -10, wantErr: true},
		{name: "invalid type", txType: "refund", amount: 100, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := BalanceDelta(tc.txType, tc.amount)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("got err %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
