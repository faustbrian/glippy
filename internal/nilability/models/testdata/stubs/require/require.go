// Package require stubs the signatures of github.com/stretchr/testify/require
// at v1.11.1 that the testify model names.
package require

type TestingT interface {
	Errorf(format string, args ...interface{})
	FailNow()
}

type Assertions struct{ t TestingT }

func Nil(t TestingT, object interface{}, msgAndArgs ...interface{}) {}

func Nilf(t TestingT, object interface{}, msg string, args ...interface{}) {}

func (a *Assertions) Nil(object interface{}, msgAndArgs ...interface{}) {}

func (a *Assertions) Nilf(object interface{}, msg string, args ...interface{}) {}

func NotNil(t TestingT, object interface{}, msgAndArgs ...interface{}) {}

func NotNilf(t TestingT, object interface{}, msg string, args ...interface{}) {}

func (a *Assertions) NotNil(object interface{}, msgAndArgs ...interface{}) {}

func (a *Assertions) NotNilf(object interface{}, msg string, args ...interface{}) {}

func NoError(t TestingT, err error, msgAndArgs ...interface{}) {}

func NoErrorf(t TestingT, err error, msg string, args ...interface{}) {}

func (a *Assertions) NoError(err error, msgAndArgs ...interface{}) {}

func (a *Assertions) NoErrorf(err error, msg string, args ...interface{}) {}

func Error(t TestingT, err error, msgAndArgs ...interface{}) {}

func Errorf(t TestingT, err error, msg string, args ...interface{}) {}

func (a *Assertions) Error(err error, msgAndArgs ...interface{}) {}

func (a *Assertions) Errorf(err error, msg string, args ...interface{}) {}

func EqualError(t TestingT, theError error, errString string, msgAndArgs ...interface{}) {}

func EqualErrorf(t TestingT, theError error, errString string, msg string, args ...interface{}) {}

func (a *Assertions) EqualError(theError error, errString string, msgAndArgs ...interface{}) {}

func (a *Assertions) EqualErrorf(theError error, errString string, msg string, args ...interface{}) {}

func ErrorContains(t TestingT, theError error, contains string, msgAndArgs ...interface{}) {}

func ErrorContainsf(t TestingT, theError error, contains string, msg string, args ...interface{}) {}

func (a *Assertions) ErrorContains(theError error, contains string, msgAndArgs ...interface{}) {}

func (a *Assertions) ErrorContainsf(theError error, contains string, msg string, args ...interface{}) {}

func True(t TestingT, value bool, msgAndArgs ...interface{}) {}

func Truef(t TestingT, value bool, msg string, args ...interface{}) {}

func (a *Assertions) True(value bool, msgAndArgs ...interface{}) {}

func (a *Assertions) Truef(value bool, msg string, args ...interface{}) {}

func False(t TestingT, value bool, msgAndArgs ...interface{}) {}

func Falsef(t TestingT, value bool, msg string, args ...interface{}) {}

func (a *Assertions) False(value bool, msgAndArgs ...interface{}) {}

func (a *Assertions) Falsef(value bool, msg string, args ...interface{}) {}

func NotEmpty(t TestingT, object interface{}, msgAndArgs ...interface{}) {}

func NotEmptyf(t TestingT, object interface{}, msg string, args ...interface{}) {}

func (a *Assertions) NotEmpty(object interface{}, msgAndArgs ...interface{}) {}

func (a *Assertions) NotEmptyf(object interface{}, msg string, args ...interface{}) {}
