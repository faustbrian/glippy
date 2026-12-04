package service

import (
	_ "legacy.example/errors/v2"
	_ "other.example/m/v2/sub" // want `other.example/m/v2/sub belongs to denied module other.example/m/v2: retired`
)
