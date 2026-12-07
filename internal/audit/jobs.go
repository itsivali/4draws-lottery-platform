package audit

import (
	"context"

	"github.com/riverqueue/river"
)

// SealArgs seals the audit rows written since the last run into the chain.
type SealArgs struct{}

// Kind implements river.JobArgs.
func (SealArgs) Kind() string { return "audit.seal" }

// VerifyArgs checks the whole chain.
type VerifyArgs struct{}

// Kind implements river.JobArgs.
func (VerifyArgs) Kind() string { return "audit.verify" }

type sealWorker struct {
	river.WorkerDefaults[SealArgs]
	chain *Chain
}

func (w *sealWorker) Work(ctx context.Context, _ *river.Job[SealArgs]) error {
	_, err := w.chain.Seal(ctx)
	return err
}

type verifyWorker struct {
	river.WorkerDefaults[VerifyArgs]
	chain *Chain
}

// Work seals first, so the check covers everything written until now.
func (w *verifyWorker) Work(ctx context.Context, _ *river.Job[VerifyArgs]) error {
	if _, err := w.chain.Seal(ctx); err != nil {
		return err
	}
	_, err := w.chain.Verify(ctx)
	return err
}

// AddWorkers registers the chain's job workers.
func AddWorkers(workers *river.Workers, chain *Chain) {
	river.AddWorker(workers, &sealWorker{chain: chain})
	river.AddWorker(workers, &verifyWorker{chain: chain})
}

// PeriodicJobs are the chain's scheduled jobs: sealing every minute, a full check every day.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(SealEvery),
			func() (river.JobArgs, *river.InsertOpts) { return SealArgs{}, nil }, &river.PeriodicJobOpts{ID: "audit.seal", RunOnStart: true}),
		river.NewPeriodicJob(river.PeriodicInterval(VerifyEvery),
			func() (river.JobArgs, *river.InsertOpts) { return VerifyArgs{}, nil }, &river.PeriodicJobOpts{ID: "audit.verify", RunOnStart: true}),
	}
}
