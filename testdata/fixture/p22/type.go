package p22

type T22 struct {
	Field int
}

type I22 interface {
	Method() int
}

func F22() int { return 22 }

func (t T22) Method() int { return t.Field }
