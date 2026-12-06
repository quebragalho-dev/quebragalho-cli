package sandbox

import (
	"reflect"
	"testing"
)

func TestSyscallTablesMatchPinnedLinuxABI(t *testing.T) {
	cases := map[string]struct {
		got  []uint32
		want []uint32
	}{
		"networkDenyX86_64": {
			got:  networkDenySyscallsX86_64,
			want: []uint32{42, 43, 44, 48, 49, 50, 51, 52, 54, 55, 101, 288, 299, 307, 310, 311, 425, 426, 427},
		},
		"networkDenyAARCH64": {
			got:  networkDenySyscallsAARCH64,
			want: []uint32{117, 200, 201, 202, 203, 204, 205, 206, 208, 209, 210, 242, 243, 269, 270, 271, 425, 426, 427},
		},
		"isolatedGuardX86_64": {
			got:  isolatedNetworkGuardSyscallsX86_64,
			want: []uint32{101, 310, 311, 425, 426, 427},
		},
		"isolatedGuardAARCH64": {
			got:  isolatedNetworkGuardSyscallsAARCH64,
			want: []uint32{117, 270, 271, 425, 426, 427},
		},
	}
	for name, tc := range cases {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Fatalf("%s = %v, want pinned ABI %v", name, tc.got, tc.want)
		}
	}
}
