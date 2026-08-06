package classical

import (
	"reflect"
	"testing"
)

func TestMovementCompatibilityDistinguishesSingleMovementFromWholeWork(t *testing.T) {
	source := `Symphony No. 40 in G Minor, K. 550: II. Andante`
	tests := []struct {
		title string
		want  bool
	}{
		{`Mozart - Symphony No. 40 in G minor, K. 550 [complete]`, true},
		{`莫扎特《G小调第40交响曲》K. 550（完整版）`, true},
		{`Mozart: Symphony No.40 in G minor, K.550 - 2. Andante`, true},
		{`Mozart: Symphony No.40 in G minor, K.550 - 1. Molto allegro`, false},
	}
	for _, tt := range tests {
		if got := MovementCompatible(source, tt.title); got != tt.want {
			t.Errorf("MovementCompatible(%q) = %v, want %v", tt.title, got, tt.want)
		}
	}
}

func TestMovementNumbersAndWholeWork(t *testing.T) {
	if got := MovementNumbers(`Symphony No. 40, K. 550: III. Menuetto`); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("movement numbers = %#v", got)
	}
	if !WholeWorkTitle(`Symphony No. 40, K. 550: I. Allegro; II. Andante`) {
		t.Fatal("multi-movement title was not work-wide")
	}
	if WholeWorkTitle(`Symphony No. 40, K. 550 - 1. Allegro`) {
		t.Fatal("single-movement title was treated as work-wide")
	}
}

func TestWorkKeyNormalizesCatalogueAliases(t *testing.T) {
	left, leftOK := WorkKey(`Mozart Symphony K. 550`)
	right, rightOK := WorkKey(`Mozart Symphony KV 550`)
	if !leftOK || !rightOK || left != right {
		t.Fatalf("work keys = %q/%v and %q/%v", left, leftOK, right, rightOK)
	}
}
