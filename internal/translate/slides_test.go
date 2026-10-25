package translate

import (
	"testing"

	"google.golang.org/api/slides/v1"
)

func TestExtractID(t *testing.T) {
	for in, want := range map[string]string{
		"https://docs.google.com/presentation/d/1AbC_-x/edit#slide=id.p": "1AbC_-x",
		"https://drive.google.com/open?id=ZZ9":                           "ZZ9",
		"1AbC":                                                           "1AbC",
	} {
		if got := ExtractID(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestCollect(t *testing.T) {
	txt := &slides.TextContent{TextElements: []*slides.TextElement{
		{StartIndex: 0, EndIndex: 8, TextRun: &slides.TextRun{Content: " Héllo \n"}},
		{StartIndex: 8, EndIndex: 9, TextRun: &slides.TextRun{Content: "\n"}},
	}}
	els := []*slides.PageElement{{ObjectId: "g", ElementGroup: &slides.Group{Children: []*slides.PageElement{
		{ObjectId: "s", Shape: &slides.Shape{Text: txt}}}}}}
	var segs []segment
	collect(els, &segs)
	if len(segs) != 1 || segs[0].core != "Héllo" || segs[0].start != 1 || segs[0].end != 6 {
		t.Fatalf("%+v", segs)
	}
}

func TestParseArray(t *testing.T) {
	got, err := parseArray("```json\n[\"a\",\"b\"]\n```", 2)
	if err != nil || got[1] != "b" {
		t.Fatal(got, err)
	}
	if _, err := parseArray(`["a"]`, 2); err == nil {
		t.Fatal("want length error")
	}
}
