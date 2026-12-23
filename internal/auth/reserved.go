// nexxo-fp: 08a7b75b
package auth

import (
	"regexp"
	"strings"
)

// A word between underscores is reserved if it holds one of these names and
// otherwise only companions and digits, as in "customersupport" or "admin24".
var reservedWord = func() *regexp.Regexp {
	const (
		names      = "administrator|admin|bank|helpdesk|help|moderator|official|root|security|staff|support|system"
		companions = "account|billing|center|customer|desk|payments|payment|service|team|wallet"
	)
	any := "(" + names + "|" + companions + "|[0-9])*"
	return regexp.MustCompile("(^|_)" + any + "(" + names + ")" + any + "(_|$)")
}()

// reservedHandle keeps new users from posing as the service. It does not catch
// lookalike spellings such as "supp0rt" or words that are not listed. Existing
// accounts are not affected.
func reservedHandle(handle string) bool {
	return strings.Contains(strings.ReplaceAll(handle, "_", ""), "nexxo") || reservedWord.MatchString(handle)
}
