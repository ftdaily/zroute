package compression

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
)

type fakeDP struct {
	calls int
	err   error
}

func (f *fakeDP) Compress(_ context.Context, r *pb.CompressRequest) (*pb.CompressResponse, error) {
	f.calls++
	var b map[string]any
	json.Unmarshal(r.Body, &b)
	messages := b["messages"].([]any)
	messages[0].(map[string]any)["content"] = "short"
	out, _ := json.Marshal(b)
	return &pb.CompressResponse{Body: out, Outcome: pb.Outcome_OUTCOME_APPLIED}, f.err
}

type readyRecovery struct {
	ready bool
	saved int
	err   error
}

func (r *readyRecovery) Ready(context.Context) bool { return r.ready }
func (r *readyRecovery) Save(context.Context, string, string, []byte) (string, error) {
	r.saved++
	return "reference", r.err
}
func TestDispatcherProtectsAndCompressesOnce(t *testing.T) {
	dp := &fakeDP{}
	d := Dispatcher{Dataplane: dp}
	raw := []byte(`{"model":"m","messages":[{"role":"tool","content":"long long redundant output","tool_call_id":"t"},{"role":"system","content":"EXACT instructions"},{"role":"user","content":"do not edit"}],"tools":[{"name":"keep"}],"reasoning_signature":"sig"}`)
	res := d.Apply(context.Background(), Request{Engine: "lite", Body: raw, Tenant: "t", Session: "s"})
	if res.Outcome != "APPLIED" || dp.calls != 1 || !bytes.Contains(res.Body, []byte("EXACT instructions")) || !bytes.Contains(res.Body, []byte("do not edit")) {
		t.Fatal(res, dp.calls)
	}
	second := d.Apply(context.Background(), Request{Engine: "lite", Body: res.Body, AlreadyCompressed: true})
	if dp.calls != 1 || second.Outcome != "SKIPPED_POLICY" {
		t.Fatal("double compression")
	}
}
func TestLossyRecoveryGate(t *testing.T) {
	dp := &fakeDP{}
	recovery := &readyRecovery{}
	d := Dispatcher{Dataplane: dp, Recovery: recovery}
	raw := []byte(`{"messages":[{"role":"tool","content":"long long redundant logs","tool_call_id":"t"}]}`)
	req := Request{Engine: "rtk", Body: raw, Tenant: "tenant", Session: "session"}
	res := d.Apply(context.Background(), req)
	if !bytes.Equal(res.Body, raw) || dp.calls != 0 {
		t.Fatal("lossy without recovery")
	}
	recovery.ready = true
	recovery.err = errors.New("write failed")
	res = d.Apply(context.Background(), req)
	if dp.calls != 0 {
		t.Fatal("lossy after failed persistence")
	}
	recovery.err = nil
	res = d.Apply(context.Background(), req)
	if dp.calls != 1 || recovery.saved != 2 || res.Outcome != "APPLIED" || res.Reference == "" {
		t.Fatal(res, dp.calls, recovery.saved)
	}
	dp.err = errors.New("timeout")
	res = d.Apply(context.Background(), req)
	if !bytes.Equal(raw, res.Body) || res.Outcome != "PASSTHROUGH_ERROR" {
		t.Fatal("did not fail open")
	}
}
