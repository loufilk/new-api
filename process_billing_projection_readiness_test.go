package main

import (
	"os"
	"strings"
	"testing"
)

func TestBillingProjectionReadinessBeforeServingOrWorkerStart(t *testing.T) {
	raw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(raw)
	gate := strings.Index(source, "model.CheckBillingProjectionProducerReady(context.Background(), model.DB)")
	resources := strings.Index(source, "err = initServingResourcesForProcess(")
	listen := strings.Index(source, "listener, err := net.Listen(")
	workers := strings.Index(source, "app.StartProcess(")
	if resources < 0 || gate <= resources || listen <= gate || workers <= gate ||
		strings.Count(source, "model.CheckBillingProjectionProducerReady(") != 1 {
		t.Fatal("producer readiness must occur once after main resources and before listener/workers")
	}
	raw, err = os.ReadFile("cmd/billing-projection/main.go")
	if err != nil {
		t.Fatal(err)
	}
	source = string(raw)
	gate = strings.Index(source, "model.CheckBillingProjectionWorkerReady(ctx, db)")
	loop := strings.Index(source, "step := func() error")
	if gate < 0 || loop <= gate || strings.Count(source, "model.CheckBillingProjectionWorkerReady(") != 1 {
		t.Fatal("standalone worker readiness must precede the processing loop")
	}
}
