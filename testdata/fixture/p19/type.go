package p19

type T19 struct {
	Field int
}

type I19 interface {
	Method() int
}

func F19() int { return 19 }

func (t T19) Method() int { return t.Field }
