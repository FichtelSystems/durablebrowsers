package secrets

import "testing"

// Holds says whether a text is one of a workspace's secret values, and nothing else.
func TestHolds(t *testing.T) {
	b, st, ws := openBox(t)
	if _, _, err := b.Set(ws, "shop", Change{Sites: &[]string{"a.example"}, Value: ptr("Kettle-7731")}); err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ws    string
		texts []string
		want  bool
	}{
		{ws, []string{"x", "Kettle-7731"}, true},
		{ws, []string{"Kettle-7732", "kettle-7731", ""}, false},
		{ws, nil, false},
		{other.ID, []string{"Kettle-7731"}, false},
	} {
		if got, err := b.Holds(c.ws, c.texts); err != nil || got != c.want {
			t.Errorf("%v in %s: %v %v, want %v", c.texts, c.ws, got, err, c.want)
		}
	}
}
