package p28

type T28 struct {
	Field int
}

type I28 interface {
	Method() int
}

func F28() int { return 28 }

func (t T28) Method() int { return t.Field }
