package caller

import "testing"

func TestMachineName(t *testing.T) {
	cases := []struct{ fqdn, computed, want string }{
		{"my-phone.tail1234.ts.net.", "x", "my-phone"},
		{"my-laptop.tail1234.ts.net", "x", "my-laptop"},
		{"", "computed", "computed"},
	}
	for _, c := range cases {
		if got := machineName(c.fqdn, c.computed); got != c.want {
			t.Errorf("machineName(%q,%q) = %q, want %q", c.fqdn, c.computed, got, c.want)
		}
	}
}
