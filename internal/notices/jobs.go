package notices

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// ProduceEvery is how often due notices are written.
const ProduceEvery = time.Minute

// ProduceArgs writes the notices that are due.
type ProduceArgs struct{}

// Kind implements river.JobArgs.
func (ProduceArgs) Kind() string { return "notices.produce" }

type produceWorker struct {
	river.WorkerDefaults[ProduceArgs]
	svc *Service
}

func (w *produceWorker) Work(ctx context.Context, _ *river.Job[ProduceArgs]) error {
	_, err := w.svc.Produce(ctx)
	return err
}

// AddWorkers registers the notice worker.
func AddWorkers(workers *river.Workers, svc *Service) {
	river.AddWorker(workers, &produceWorker{svc: svc})
}

// PeriodicJobs are the scheduled notice jobs.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(ProduceEvery),
			func() (river.JobArgs, *river.InsertOpts) { return ProduceArgs{}, &river.InsertOpts{MaxAttempts: 1} },
			&river.PeriodicJobOpts{ID: "notices.produce"}),
	}
}
