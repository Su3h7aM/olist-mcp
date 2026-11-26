package accounts

import "testing"

func TestValidateSlug(t *testing.T) {
	for _, tc := range []struct {
		slug  string
		valid bool
	}{
		{
			slug:  "empresa_01",
			valid: true,
		},
		{
			slug:  "",
			valid: false,
		},
		{
			slug:  "Upper",
			valid: false,
		},
		{
			slug:  "a-b",
			valid: false,
		},
		{
			slug:  "abcdefghijklmnopqrstuvwxyzabcdefghijklmno",
			valid: false,
		},
	} {
		if (ValidateSlug(tc.slug) == nil) != tc.valid {
			t.Errorf("ValidateSlug(%q)", tc.slug)
		}
	}
}
