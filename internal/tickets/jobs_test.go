package tickets

import (
	"testing"

	"github.com/riverqueue/river"
)

func TestJobs_TheDailyReconciliationIsRegisteredAndScheduled(t *testing.T) {
	if (ReconcileArgs{}).Kind() != "tickets.reconcile" {
		t.Fatal("job kind changed: queued jobs would no longer find their worker")
	}
	workers := river.NewWorkers()
	AddWorkers(workers, &Service{})
	if err := river.AddWorkerSafely(workers, &reconcileWorker{}); err == nil {
		t.Fatal("the reconciliation worker was not registered")
	}
	if jobs := PeriodicJobs(); len(jobs) != 1 {
		t.Fatalf("%d periodic jobs", len(jobs))
	}
}
