// Package issue makes what people take away from the gateway: kubeconfigs and join tokens of a hosted cluster, and
// links to boot media. Nothing it makes is kept or logged here.
package issue

import (
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// lifetime checks a wanted lifetime. A value out of range is refused, not changed: nobody should find out later that
// access ended earlier, or lasted longer, than asked.
func lifetime(seconds int64, def, minimum, maximum time.Duration) (time.Duration, error) {
	if seconds == 0 {
		return def, nil
	}
	// Compared in seconds: a huge number must not overflow into a small duration.
	if seconds < int64(minimum/time.Second) || seconds > int64(maximum/time.Second) {
		return 0, apierrors.NewBadRequest(fmt.Sprintf("ttlSeconds must be from %d to %d", minimum/time.Second, maximum/time.Second))
	}
	return time.Duration(seconds) * time.Second, nil
}
