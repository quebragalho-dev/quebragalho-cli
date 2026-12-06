package oauth

import (
	"time"
)

const DefaultDeviceCodeLifetime = 10 * time.Minute

type DeviceAuth struct {
	DeviceCode              string
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string
	Interval                time.Duration
	ExpiresAt               time.Time
}
