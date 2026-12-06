//go:build plan9

package providerio

var dialPreSendErrnos = []error{}

func isConnResetErrno(error) bool { return false }
