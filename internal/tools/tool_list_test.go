package tools

import (
	"reflect"
	"testing"
)

func TestParseToolListSplitsSeparatorsAndDeduplicates(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []string
	}{
		{name: "comma", value: "read_file,edit_file,bash", want: []string{"read_file", "edit_file", "bash"}},
		{name: "spaces tabs and newlines", value: "read_file edit_file\tbash\nwrite_file", want: []string{"read_file", "edit_file", "bash", "write_file"}},
		{name: "empty elements", value: ",read_file,,  edit_file,\t,\n,bash,", want: []string{"read_file", "edit_file", "bash"}},
		{name: "deduplicates", value: "read_file,edit_file,read_file edit_file", want: []string{"read_file", "edit_file"}},
		{name: "unicode whitespace is trimmed", value: "read_file,\u00a0Task", want: []string{"read_file", "Task"}},
		{name: "form feed is trimmed", value: "read_file,\fTask", want: []string{"read_file", "Task"}},
		{name: "vertical tab is trimmed", value: "read_file,\vgenerate_image", want: []string{"read_file", "generate_image"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ParseToolList(test.value)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ParseToolList(%q) = %#v, want %#v", test.value, got, test.want)
			}
		})
	}
}
