// Package v1alpha1 holds Cloister's API: hosted Kubernetes clusters, their
// node pools, the node providers, and the bare-metal inventory.
// +kubebuilder:object:generate=true
// +groupName=cloister.magesgate.com
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the API group and version of every kind in this package.
var GroupVersion = schema.GroupVersion{Group: "cloister.magesgate.com", Version: "v1alpha1"}

// SchemeBuilder registers the kinds of this package.
var SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)

// AddToScheme adds the kinds of this package to a scheme.
var AddToScheme = SchemeBuilder.AddToScheme

func addKnownTypes(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion,
		&HostedCluster{}, &HostedClusterList{},
		&NodePool{}, &NodePoolList{},
		&NodeProvider{}, &NodeProviderList{},
		&Host{}, &HostList{},
		&BootMedia{}, &BootMediaList{},
		&CloisterConfig{}, &CloisterConfigList{},
	)
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}
