package p24

type T24 struct {
	Field int
}

type I24 interface {
	Method() int
}

func F24() int { return 24 }

func (t T24) Method() int { return t.Field }
