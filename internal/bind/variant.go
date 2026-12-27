package bind

import (
	"bytes"
	"slices"
)

type Variant[T any] struct {
	Source  []byte
	Targets []T
}

func Variants[T any](targets []T, source func(T) []byte) []Variant[T] {
	var variants []Variant[T]
	for _, target := range targets {
		data := source(target)
		i := slices.IndexFunc(variants, func(v Variant[T]) bool { return bytes.Equal(v.Source, data) })
		if i < 0 {
			variants = append(variants, Variant[T]{Source: data, Targets: []T{target}})
		} else {
			variants[i].Targets = append(variants[i].Targets, target)
		}
	}
	return variants
}
