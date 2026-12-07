package usn

import (
	"strings"
	"testing"
)

func TestParseCSVSample(t *testing.T) {
	sample := `64860604320,"f36832ae-e718-41cc-afc0-85cee4d5ac55.tmp",80,0x80000100,"文件创建 | 关闭","2026/12/4 16:44:11",0x00000020,"存档",0000000000000000006a0000000e3855,0000000000000000000100000001902d,0x00000000,"*无*",0,3,0,160
64860604464,"f36832ae-e718-41cc-afc0-85cee4d5ac55.tmp",80,0x00000004,"数据截断","2026/12/4 16:44:11",0x00000020,"存档",0000000000000000006a0000000e3855,0000000000000000000100000001902d,0x00000000,"*无*",0,3,0,160
64860604752,"000003.log",20,0x00000002,"数据扩展","2026/12/4 16:44:12",0x00000020,"存档",000000000000000000c900000000ece8,0000000000000000051800000000ebfe,0x00000000,"*无*",0,3,0,96`
	recs, err := parseCSV(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("got %d recs", len(recs))
	}
	r := recs[0]
	if r.USN != 64860604320 || r.FileName != "f36832ae-e718-41cc-afc0-85cee4d5ac55.tmp" || r.Reason != 0x80000100 || r.FileRef != "0x0000000000000000006a0000000e3855" || r.ParentRef != "0x0000000000000000000100000001902d" {
		t.Fatalf("rec0 = %+v", r)
	}
	if !recs[0].contentChanged() || !recs[0].isCreate() {
		t.Error("rec0 should be create")
	}
	if recs[2].Reason != 0x2 || !recs[2].contentChanged() {
		t.Error("rec2 should be data extend")
	}
	if lastUSN(recs) != 64860604752 {
		t.Error("lastUSN wrong")
	}
}
