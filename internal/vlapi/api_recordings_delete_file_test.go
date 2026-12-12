package vlapi

import (
	"context"
	"encoding/json"
	"testing"
)

type fileDeleteController struct {
	VODController
	whole bool
	file  string
}

func (c *fileDeleteController) DeleteVOD(context.Context, string, DeleteOptions) error {
	c.whole = true
	return nil
}
func (c *fileDeleteController) DeleteVODFile(_ context.Context, _ string, file string, _ DeleteOptions) error {
	c.file = file
	return nil
}

func TestDeleteVODFileRequestDoesNotDeleteFolder(t *testing.T) {
	ctl := &fileDeleteController{}
	s := &Service{vodsCtl: ctl}
	r := &fakeRequest{data: []byte(`{"dir":"/archive/session","file":"vod2.mp4","source":"web"}`)}
	s.handleDeleteVOD(r)
	var response envelope
	if err := json.Unmarshal(r.reply, &response); err != nil {
		t.Fatal(err)
	}
	if !response.OK || ctl.whole || ctl.file != "vod2.mp4" {
		t.Fatalf("file delete routed incorrectly: %+v %+v", ctl, response)
	}
}
