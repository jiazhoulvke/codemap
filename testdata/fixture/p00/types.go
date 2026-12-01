package p00

type Greeter interface {
	Greet() string
}

type Impl struct {
	Name string
}

func (i Impl) Greet() string { return i.Name }

func helper() int { return 42 }

func New(name string) Impl {
	_ = helper()
	return Impl{Name: name}
}
