package p25

type T25 struct {
	Field int
}

type I25 interface {
	Method() int
}

func F25() int { return 25 }

func (t T25) Method() int { return t.Field }
