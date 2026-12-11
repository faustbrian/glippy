// Package assert stubs the signatures of github.com/stretchr/testify/assert
// at v1.11.1 that the testify model names.
package assert

type TestingT interface {
	Errorf(format string, args ...interface{})
}

type Assertions struct{ t TestingT }

func Nil(t TestingT, object interface{}, msgAndArgs ...interface{}) bool { return true }

func Nilf(t TestingT, object interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Nil(object interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Nilf(object interface{}, msg string, args ...interface{}) bool { return true }

func NotNil(t TestingT, object interface{}, msgAndArgs ...interface{}) bool { return true }

func NotNilf(t TestingT, object interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) NotNil(object interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) NotNilf(object interface{}, msg string, args ...interface{}) bool { return true }

func NoError(t TestingT, err error, msgAndArgs ...interface{}) bool { return true }

func NoErrorf(t TestingT, err error, msg string, args ...interface{}) bool { return true }

func (a *Assertions) NoError(err error, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) NoErrorf(err error, msg string, args ...interface{}) bool { return true }

func Error(t TestingT, err error, msgAndArgs ...interface{}) bool { return true }

func Errorf(t TestingT, err error, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Error(err error, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Errorf(err error, msg string, args ...interface{}) bool { return true }

func EqualError(t TestingT, theError error, errString string, msgAndArgs ...interface{}) bool { return true }

func EqualErrorf(t TestingT, theError error, errString string, msg string, args ...interface{}) bool { return true }

func (a *Assertions) EqualError(theError error, errString string, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) EqualErrorf(theError error, errString string, msg string, args ...interface{}) bool { return true }

func ErrorContains(t TestingT, theError error, contains string, msgAndArgs ...interface{}) bool { return true }

func ErrorContainsf(t TestingT, theError error, contains string, msg string, args ...interface{}) bool { return true }

func (a *Assertions) ErrorContains(theError error, contains string, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) ErrorContainsf(theError error, contains string, msg string, args ...interface{}) bool { return true }

func True(t TestingT, value bool, msgAndArgs ...interface{}) bool { return true }

func Truef(t TestingT, value bool, msg string, args ...interface{}) bool { return true }

func (a *Assertions) True(value bool, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Truef(value bool, msg string, args ...interface{}) bool { return true }

func False(t TestingT, value bool, msgAndArgs ...interface{}) bool { return true }

func Falsef(t TestingT, value bool, msg string, args ...interface{}) bool { return true }

func (a *Assertions) False(value bool, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Falsef(value bool, msg string, args ...interface{}) bool { return true }

func NotEmpty(t TestingT, object interface{}, msgAndArgs ...interface{}) bool { return true }

func NotEmptyf(t TestingT, object interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) NotEmpty(object interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) NotEmptyf(object interface{}, msg string, args ...interface{}) bool { return true }

func Equal(t TestingT, expected, actual interface{}, msgAndArgs ...interface{}) bool { return true }

func Equalf(t TestingT, expected, actual interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Equal(expected, actual interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Equalf(expected, actual interface{}, msg string, args ...interface{}) bool { return true }

func NotEqual(t TestingT, expected, actual interface{}, msgAndArgs ...interface{}) bool { return true }

func NotEqualf(t TestingT, expected, actual interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) NotEqual(expected, actual interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) NotEqualf(expected, actual interface{}, msg string, args ...interface{}) bool { return true }

func Greater(t TestingT, e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func Greaterf(t TestingT, e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Greater(e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Greaterf(e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func GreaterOrEqual(t TestingT, e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func GreaterOrEqualf(t TestingT, e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) GreaterOrEqual(e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) GreaterOrEqualf(e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func Less(t TestingT, e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func Lessf(t TestingT, e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Less(e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Lessf(e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func LessOrEqual(t TestingT, e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func LessOrEqualf(t TestingT, e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func (a *Assertions) LessOrEqual(e1 interface{}, e2 interface{}, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) LessOrEqualf(e1 interface{}, e2 interface{}, msg string, args ...interface{}) bool { return true }

func Len(t TestingT, object interface{}, length int, msgAndArgs ...interface{}) bool { return true }

func Lenf(t TestingT, object interface{}, length int, msg string, args ...interface{}) bool { return true }

func (a *Assertions) Len(object interface{}, length int, msgAndArgs ...interface{}) bool { return true }

func (a *Assertions) Lenf(object interface{}, length int, msg string, args ...interface{}) bool { return true }
