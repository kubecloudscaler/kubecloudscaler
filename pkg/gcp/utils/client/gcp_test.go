package client

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
)

var _ = Describe("GetClient", func() {
	It("rejects a secret without service-account-key.json", func() {
		cs, err := GetClient(context.Background(), &corev1.Secret{Data: map[string][]byte{}})
		Expect(err).To(MatchError(ContainSubstring("service-account-key.json not found in secret")))
		Expect(cs).To(BeNil())
	})

	It("rejects an invalid service account key", func() {
		cs, err := GetClient(context.Background(), &corev1.Secret{Data: map[string][]byte{
			"service-account-key.json": []byte("not-json"),
		}})
		Expect(err).To(MatchError(ContainSubstring("with secret credentials")))
		Expect(cs).To(BeNil())
	})
})
