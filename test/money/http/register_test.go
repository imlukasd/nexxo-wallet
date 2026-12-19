// nexxo-fp: af25d5bf
//go:build money_http

package moneyhttp_test

import "nexxo.local/wallet/internal/money"

func init() {
	register = money.Register
}
