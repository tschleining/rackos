package discovery

import (
	"errors"
	"time"
)

const (
	MaxStoredJobs  = 32
	MaxResultBytes = 128 * 1024
	StorageTimeout = 10 * time.Second
)

type JobState string

const (
	JobRunning     JobState = "running"
	JobCompleted   JobState = "completed"
	JobFailed      JobState = "failed"
	JobCancelled   JobState = "cancelled"
	JobInterrupted JobState = "interrupted"
)

type FailureReason string

const (
	FailureNone     FailureReason = ""
	FailureTimeout  FailureReason = "timeout"
	FailureInternal FailureReason = "internal_failure"
)

var (
	ErrJobNotFound = errors.New(
		"discovery job not found",
	)

	ErrJobNotRunning = errors.New(
		"discovery job is not running",
	)

	ErrInvalidJob = errors.New(
		"invalid discovery job",
	)

	ErrInvalidScanResult = errors.New(
		"invalid discovery scan result",
	)

	ErrRepositoryFailure = errors.New(
		"discovery repository operation failed",
	)

	ErrServiceUnavailable = errors.New(
		"discovery service unavailable",
	)
)

type Job struct {
	ID            string
	Network       string
	State         JobState
	StartedAt     time.Time
	CompletedAt   *time.Time
	FailureReason FailureReason
}

type JobDetail struct {
	Job
	Result *ScanResult
}
