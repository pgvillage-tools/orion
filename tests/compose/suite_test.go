// Package compose_test runs the compose example (examples/compose, docs/deploy/compose.md) with the images of this
// build, front to back: up, bootstrap, init, a query through the proxy, a spec change and a failover, all with the
// commands the docs give.
package compose_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestCompose(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Compose Suite")
}
