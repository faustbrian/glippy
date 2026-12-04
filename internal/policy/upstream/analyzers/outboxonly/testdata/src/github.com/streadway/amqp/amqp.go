package amqp

type Publishing struct{ Body []byte }

type Channel struct{}

func (*Channel) Publish(string, string, bool, bool, Publishing) error { return nil }
