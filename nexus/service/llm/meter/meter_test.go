package meter

import (
	"context"
	"testing"
	"time"

	"flame/nexus/service/llm/gateway"
)

func TestEstimateTokens(t *testing.T) {
	if n := EstimateTokens(nil, nil); n != 0 {
		t.Fatalf("empty estimate = %d, want 0", n)
	}
	msgs := []gateway.Message{{Role: "user", Content: "hello world this is a prompt"}}
	tools := []gateway.ToolDef{{Name: "search", Description: "search docs"}}
	if n := EstimateTokens(msgs, tools); n <= 0 {
		t.Fatalf("estimate = %d, want > 0", n)
	}
	if n := estimateContentTokens("你好世界"); n <= 0 {
		t.Fatalf("content estimate = %d, want > 0", n)
	}
}

func TestComputeCostAndRecord(t *testing.T) {
	info := CallInfo{Schema: "t0", Source: "agent", ModelName: "m", InputPrice: 2, OutputPrice: 8}
	c := computeCost(info, 1000000, 500000)
	if c == nil || *c != 6 { // 1M*2 + 0.5M*8 = 2 + 4
		t.Fatalf("cost = %v, want 6", c)
	}
	noPrice := computeCost(CallInfo{Schema: "t0"}, 1000, 1000)
	if noPrice != nil {
		t.Fatalf("cost without prices = %v, want nil", *noPrice)
	}
	rec := makeRecord(info, 100, 50, "provider", "ok", "", 120*time.Millisecond, time.Now())
	if rec.TotalTokens != 150 || rec.PromptTokens != 100 || rec.CompletionTokens != 50 || rec.UsageSource != "provider" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.InitiatorKind != "system" || rec.LatencyMs < 100 {
		t.Fatalf("attribution/latency wrong: %+v", rec)
	}
}

type fakeGateway struct {
	stream func(context.Context, gateway.ModelInput, []gateway.Message, []gateway.ToolDef) (<-chan gateway.StreamChunk, error)
}

func (f *fakeGateway) Provision(string, gateway.ModelInput, gateway.ProviderInput) (string, error) {
	return "", nil
}
func (f *fakeGateway) Deprovision(string, gateway.ModelInput, gateway.ProviderInput) error {
	return nil
}
func (f *fakeGateway) ListProvisioned(string) ([]gateway.ProvisionedModel, error)     { return nil, nil }
func (f *fakeGateway) Update(string, gateway.ModelInput, gateway.ProviderInput) error { return nil }
func (f *fakeGateway) DeprovisionAll(string) (int, error)                             { return 0, nil }
func (f *fakeGateway) Generate(context.Context, gateway.ModelInput, []gateway.Message, []gateway.ToolDef) (gateway.GenerateResponse, error) {
	return gateway.GenerateResponse{}, nil
}
func (f *fakeGateway) Stream(ctx context.Context, m gateway.ModelInput, msgs []gateway.Message, tools []gateway.ToolDef) (<-chan gateway.StreamChunk, error) {
	return f.stream(ctx, m, msgs, tools)
}

func TestStreamForwardsChunksAndUsage(t *testing.T) {
	prev := gateway.Current
	defer func() { gateway.Current = prev }()
	gateway.Current = &fakeGateway{stream: func(context.Context, gateway.ModelInput, []gateway.Message, []gateway.ToolDef) (<-chan gateway.StreamChunk, error) {
		ch := make(chan gateway.StreamChunk, 4)
		ch <- gateway.StreamChunk{Content: "he"}
		ch <- gateway.StreamChunk{Content: "llo"}
		ch <- gateway.StreamChunk{Usage: &gateway.Usage{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6, Source: "provider"}}
		ch <- gateway.StreamChunk{Done: true}
		close(ch)
		return ch, nil
	}}

	// Empty schema: Admit / ledger recording are skipped, the forwarding path is what is under test.
	out, err := Stream(context.Background(), CallInfo{}, gateway.ModelInput{GatewayModel: "m"}, nil, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var text string
	var usage *gateway.Usage
	for c := range out {
		text += c.Content
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	if text != "hello" || usage == nil || usage.TotalTokens != 6 {
		t.Fatalf("text=%q usage=%+v", text, usage)
	}
}
