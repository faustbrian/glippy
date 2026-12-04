package domain

import gomoney "github.com/faustbrian/go-money/v3"

type Invoice struct {
	Total gomoney.Money
}
