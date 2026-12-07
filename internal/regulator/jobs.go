package regulator

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// CollectEvery is how often reports are collected and, with a reporter, sent.
const CollectEvery = time.Hour

// CollectArgs collects the reports that are due and sends the waiting ones.
type CollectArgs struct{}

// Kind implements river.JobArgs.
func (CollectArgs) Kind() string { return "regulator.collect" }

type collectWorker struct {
	river.WorkerDefaults[CollectArgs]
	svc *Service
}

func (w *collectWorker) Work(ctx context.Context, _ *river.Job[CollectArgs]) error {
	if _, err := w.svc.Collect(ctx); err != nil {
		return err
	}
	_, err := w.svc.Send(ctx)
	return err
}

// AddWorkers registers the regulator's job worker.
func AddWorkers(workers *river.Workers, svc *Service) {
	river.AddWorker(workers, &collectWorker{svc: svc})
}

// PeriodicJobs are the regulator's scheduled jobs.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(CollectEvery),
			func() (river.JobArgs, *river.InsertOpts) { return CollectArgs{}, nil }, &river.PeriodicJobOpts{ID: "regulator.collect", RunOnStart: true}),
	}
}
