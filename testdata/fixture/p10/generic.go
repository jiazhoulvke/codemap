package p10

func Identity[T any](t T) T { return t }

type Box[T any] struct {
	V T
}

func (b Box[T]) Get() T { return b.V }
