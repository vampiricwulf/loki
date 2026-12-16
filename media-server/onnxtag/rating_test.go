//go:build cgo

package onnxtag

import (
	"reflect"
	"testing"
)

// wd-style label layout: four rating classes, then general and character tags.
func ratingTestOptions() Options {
	return Options{
		Labels:             []string{"general", "sensitive", "questionable", "explicit", "1girl", "solo", "hatsune_miku"},
		RatingIndices:      []int{0, 1, 2, 3},
		GeneralIndices:     []int{4, 5},
		CharacterIndices:   []int{6},
		GeneralThreshold:   0.35,
		CharacterThreshold: 0.85,
	}
}

func TestScoresToTagsEmitsTopRatingFirst(t *testing.T) {
	scores := []float32{0.10, 0.60, 0.25, 0.05, 0.50, 0.90, 0.95}
	got := scoresToTags(scores, ratingTestOptions())
	want := []string{"sensitive:0.60000", "hatsune_miku:0.95000", "solo:0.90000", "1girl:0.50000"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scoresToTags = %v; want %v", got, want)
	}
}

// The rating has no threshold: exactly one is reported however unsure the
// model is, even when nothing else clears its own threshold.
func TestScoresToTagsRatingIgnoresThresholds(t *testing.T) {
	scores := []float32{0.02, 0.01, 0.03, 0.01, 0.10, 0.10, 0.10}
	got := scoresToTags(scores, ratingTestOptions())
	want := []string{"questionable:0.03000"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scoresToTags = %v; want %v", got, want)
	}
}

// A label file without rating rows (or indices past the model's outputs)
// leaves the tag list as it was before ratings were reported.
func TestScoresToTagsWithoutRatingClasses(t *testing.T) {
	scores := []float32{0.10, 0.60, 0.25, 0.05, 0.50, 0.90, 0.95}
	for name, idx := range map[string][]int{"none": nil, "out of range": {-1, 99}} {
		opts := ratingTestOptions()
		opts.RatingIndices = idx
		got := scoresToTags(scores, opts)
		want := []string{"hatsune_miku:0.95000", "solo:0.90000", "1girl:0.50000"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: scoresToTags = %v; want %v", name, got, want)
		}
	}
}
