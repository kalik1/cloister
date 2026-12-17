package infra

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// conditionPaused is Cluster API's: True while the controllers leave the object alone.
const conditionPaused = "Paused"

func setReady(conds *[]metav1.Condition, generation int64, ok bool, reason, message string) {
	setCondition(conds, v1.ConditionReady, generation, ok, reason, message)
}

func setPaused(conds *[]metav1.Condition, generation int64, paused bool) {
	if paused {
		setCondition(conds, conditionPaused, generation, true, "Paused", "The cluster is paused: nothing is changed")
		return
	}
	setCondition(conds, conditionPaused, generation, false, "NotPaused", "")
}

func setCondition(conds *[]metav1.Condition, kind string, generation int64, ok bool, reason, message string) {
	status := metav1.ConditionFalse
	if ok {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(conds, metav1.Condition{Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: generation})
}
