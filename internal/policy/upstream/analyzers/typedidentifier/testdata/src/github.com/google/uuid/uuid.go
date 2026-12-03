package uuid

type UUID [16]byte

type NullUUID struct{ UUID UUID }
