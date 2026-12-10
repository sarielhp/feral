package jmap

import (
	"reflect"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// JMAP declares one fact -- its folders carry server roles -- and leaves
// every other capability at the conventional default, so system folders
// are discovered and spam is the configured folder.
func TestJMAPCapabilities(t *testing.T) {
	c := NewClient(cfg_acc.AccountConfig{Name: "j", Type: "jmap"}, &cfg_g.Config{}, report.Discard())
	want := mailclient.Capabilities{FoldersHaveRoles: true}
	if got := c.Capabilities(); !reflect.DeepEqual(got, want) {
		t.Errorf("Capabilities() = %+v, want %+v", got, want)
	}
}
