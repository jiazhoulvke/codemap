package p12

type hidden struct{}

func (h hidden) secret() int { return 1 }

func doSecret() int { return hidden{}.secret() }
