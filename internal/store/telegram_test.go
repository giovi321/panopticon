package store

import (
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
)

func TestNoticeData(t *testing.T) {
	s := openTemp(t)
	if err := s.InsertNotices([]channels.NewNotice{{Channel: "tg", Kind: "gate_summary", Title: "t", Ref: "gate:1", Data: `{"holds":[]}`}}, gateT0); err != nil {
		t.Fatal(err)
	}
	ns, err := s.DueNotices("tg", gateT0, 10)
	if err != nil || len(ns) != 1 {
		t.Fatalf("notices %v %v", ns, err)
	}
	data, err := s.NoticeData(ns[0].ID)
	if err != nil || data != `{"holds":[]}` {
		t.Errorf("data %q %v", data, err)
	}
	if data, err := s.NoticeData(999999); err != nil || data != "" {
		t.Errorf("unknown notice: %q %v", data, err)
	}
}
