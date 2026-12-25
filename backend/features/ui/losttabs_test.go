package ui_test

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ui"
)

// A mui.tabs child no tab shows is named with its fix (forge 099-056)
func TestLostTabs(t *testing.T) {
	var root ui.Node
	if err := json.Unmarshal([]byte(`{"type":"mui.stack","key":"root","children":[
		{"type":"mui.tabs","key":"views","props":{"tabs":[{"value":"mine"},{"value":"all"}]},"children":[
			{"type":"mui.box","key":"mineBox"},{"type":"mui.box","key":"all"}]},
		{"type":"mui.tabs","key":"nav","props":{"tabs":[{"value":"a"}]}},
		{"type":"mui.tabs","key":"bound","bind":{"tabs":"props.views"},"children":[{"type":"mui.box","key":"x"}]}]}`), &root); err != nil {
		t.Fatal(err)
	}
	got := ui.LostTabs(&root)
	if len(got) != 1 || got[0].Path != "template.root/views/mineBox" || got[0].Fix == "" {
		t.Errorf("lost tabs: %+v", got)
	}
}
