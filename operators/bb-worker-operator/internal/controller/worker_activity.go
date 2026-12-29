package controller

import (
	"context"
	"fmt"
	"strconv"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	corev1 "k8s.io/api/core/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// bb_worker registers one worker ID per execution thread. A single busy
// thread protects the whole pod. Never treat a missing registration, a
// duplicate thread or a partial list as evidence of idleness.
type podActivity struct {
	node    string
	threads map[int]bool
	busy    bool
}

func (a *podActivity) observe(state *bqs.WorkerState, concurrency int) {
	id := state.GetId()
	if a.busy || id["node"] != a.node || state.CurrentOperation != nil {
		a.busy = true
		return
	}
	index, ok := workerThreadIndex(id, concurrency)
	if !ok {
		a.busy = true
		return
	}
	if a.threads[index] {
		a.busy = true
	}
	a.threads[index] = true
}

func (a *podActivity) idle(concurrency int) bool {
	return a != nil && !a.busy && len(a.threads) == concurrency
}

// Query the actual runner queue, even if KEDA watches a different queue
// or uses a custom query. Keep no operation data between requests.
func workerActivity(ctx context.Context, scheduler bqs.BuildQueueStateClient, worker *bbv1.RbeWorker, pods []*corev1.Pod) (map[string]*podActivity, error) {
	activity := make(map[string]*podActivity, len(pods))
	for _, pod := range pods {
		activity[pod.Name] = &podActivity{node: pod.Spec.NodeName, threads: make(map[int]bool)}
	}
	if len(pods) == 0 {
		// At zero replicas the queue might not exist yet.
		return activity, nil
	}
	req := queueWorkersRequest(worker, 500)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var seen, total uint32
	for {
		page, err := scheduler.ListWorkers(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("list scheduler workers: %w", err)
		}
		info := page.GetPaginationInfo()
		if info == nil || info.StartIndex != seen || (seen > 0 && info.TotalEntries != total) {
			return nil, fmt.Errorf("inconsistent ListWorkers pagination after %d workers", seen)
		}
		total = info.TotalEntries
		for _, state := range page.Workers {
			if a := activity[state.GetId()["pod"]]; a != nil {
				a.observe(state, int(generatedConcurrency(worker)))
			}
		}
		seen += uint32(len(page.Workers))
		if seen == total {
			return activity, nil
		}
		if seen > total || len(page.Workers) == 0 {
			return nil, fmt.Errorf("invalid ListWorkers page after %d workers", seen)
		}
		req.StartAfter = &bqs.ListWorkersRequest_StartAfter{WorkerId: page.Workers[len(page.Workers)-1].GetId()}
	}
}

func queueWorkersRequest(worker *bbv1.RbeWorker, pageSize uint32) *bqs.ListWorkersRequest {
	generated := worker.Spec.Config.Generated
	queue := &bqs.SizeClassQueueName{
		PlatformQueueName: &bqs.PlatformQueueName{
			InstanceNamePrefix: generated.InstanceNamePrefix,
			Platform:           workerPlatform(generated),
		},
		SizeClass: uint32(defaultInt32(generated.SizeClass, 0)),
	}
	return &bqs.ListWorkersRequest{
		Filter:   &bqs.ListWorkersRequest_Filter{Type: &bqs.ListWorkersRequest_Filter_All{All: queue}},
		PageSize: pageSize,
	}
}

// Multi-thread workers use zero-padded decimal IDs. A single thread omits the label.
func workerThreadIndex(id map[string]string, concurrency int) (int, bool) {
	thread, present := id["thread"]
	if concurrency == 1 {
		return 0, !present
	}
	index, err := strconv.Atoi(thread)
	return index, err == nil && index >= 0 && index < concurrency
}
