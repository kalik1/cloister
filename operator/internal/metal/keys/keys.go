// Package keys keeps the boot server's secrets in cloister-system: its CA, its serving certificate, the key that
// signs downloads and the key behind enrolment tokens. Each is a Secret of its own, so that whoever needs one of
// them (the gateway: the signing key) does not get the others.
package keys

import (
	"context"
	"crypto/rand"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// Names of the Secrets.
const (
	CASecret        = "cloister-boot-ca"
	ServingSecret   = "cloister-boot-serving"
	EnrolmentSecret = "cloister-boot-enrolment"
	SigningSecret   = signedurl.SecretName

	keyData = signedurl.SecretKey
	keySize = 32
)

// Store reads and makes the Secrets.
type Store struct {
	Client    client.Client
	Namespace string
}

// SigningKey signs download links.
func (s *Store) SigningKey(ctx context.Context) ([]byte, error) { return s.random(ctx, SigningSecret) }

// EnrolmentKey makes enrolment tokens.
func (s *Store) EnrolmentKey(ctx context.Context) ([]byte, error) {
	return s.random(ctx, EnrolmentSecret)
}

func (s *Store) random(ctx context.Context, name string) ([]byte, error) {
	secret, err := s.ensure(ctx, name, corev1.SecretTypeOpaque, func() (map[string][]byte, error) {
		b := make([]byte, keySize)
		rand.Read(b) // never fails: the runtime stops the program instead
		return map[string][]byte{keyData: b}, nil
	})
	if err != nil {
		return nil, err
	}
	if len(secret.Data[keyData]) < keySize {
		return nil, fmt.Errorf("the Secret %s/%s has no usable %q; delete it and Cloister makes a new one", s.Namespace, name, keyData)
	}
	return secret.Data[keyData], nil
}

// ensure reads a Secret and makes it when it is missing. Two servers that start together end up with the same one.
func (s *Store) ensure(ctx context.Context, name string, kind corev1.SecretType, make func() (map[string][]byte, error)) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	at := client.ObjectKey{Namespace: s.Namespace, Name: name}
	err := s.Client.Get(ctx, at, secret)
	if err == nil || !apierrors.IsNotFound(err) {
		return secret, wrap(name, err)
	}
	data, err := make()
	if err != nil {
		return nil, err
	}
	secret = &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: name, Labels: map[string]string{
			v1alpha1.LabelManaged: v1alpha1.ManagedBy, v1alpha1.LabelRole: "boot",
		}},
		Type: kind, Data: data,
	}
	err = s.Client.Create(ctx, secret)
	if apierrors.IsAlreadyExists(err) {
		err = s.Client.Get(ctx, at, secret)
	}
	return secret, wrap(name, err)
}

func wrap(name string, err error) error {
	if err != nil {
		return fmt.Errorf("the boot server's Secret %s: %w", name, err)
	}
	return nil
}
