package textnorm

import (
	"testing"
)

func TestNormalizationAndSourceOffsets(t *testing.T) {
	cases := map[string]string{
		"أَحْـمَد ٱلْمَشْرُوع ١٢٣ ۱۲۳":                        "احمد مشروع 123 123",
		"إدارة آمال رؤى بئر مدرسة":                            "اداره امال روي بير مدرسه",
		"والمشروع بالمشروع كالمشروع فالمشروع للمشروع المشروع": "مشروع مشروع مشروع مشروع مشروع مشروع",
		"القط الف":       "القط الف",
		"ﻣﺸﺮﻭﻉ ＳＣＨＥＤＵＬＥ": "مشروع schedule",
		"أﺣﹷﻣﺪ":          "احمد",
		"Échéance ﬁnal":  "échéance final",
	}
	for input, want := range cases {
		if got := Normalize(input); got != want {
			t.Errorf("%q: %q want %q", input, got, want)
		}
	}
	src := "أول ﷲ  أَحْـمَد..."
	r := []rune(src)
	tokens := Tokens(src)
	if len(tokens) != 3 || string(r[tokens[1].Start:tokens[1].End]) != "ﷲ" ||
		string(r[tokens[2].Start:tokens[2].End]) != "أَحْـمَد" {
		t.Fatalf("source offsets: %#v", tokens)
	}
}
