package relay

import "fmt"

const (
	DefaultMaxBitrateKbps = 768
	DefaultMaxConcurrent  = 2
)

type Policy struct {
	MaxBitrateKbps int
	MaxConcurrent  int
}

func DefaultPolicy() Policy {
	return Policy{
		MaxBitrateKbps: DefaultMaxBitrateKbps,
		MaxConcurrent:  DefaultMaxConcurrent,
	}
}

func (p Policy) Allow(requestedBitrateKbps, currentConcurrent int) error {
	p = p.withDefaults()

	if requestedBitrateKbps <= 0 {
		return fmt.Errorf("bitrate must be positive")
	}
	if currentConcurrent < 0 {
		return fmt.Errorf("concurrency must not be negative")
	}
	if requestedBitrateKbps > p.MaxBitrateKbps {
		return fmt.Errorf("bitrate %d exceeds limit %d", requestedBitrateKbps, p.MaxBitrateKbps)
	}
	if currentConcurrent >= p.MaxConcurrent {
		return fmt.Errorf("concurrency %d exceeds limit %d", currentConcurrent, p.MaxConcurrent)
	}

	return nil
}

func (p Policy) withDefaults() Policy {
	if p.MaxBitrateKbps <= 0 {
		p.MaxBitrateKbps = DefaultMaxBitrateKbps
	}
	if p.MaxConcurrent <= 0 {
		p.MaxConcurrent = DefaultMaxConcurrent
	}
	return p
}
