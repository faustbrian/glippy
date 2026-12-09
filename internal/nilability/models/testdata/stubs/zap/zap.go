// Package zap stubs the signatures of go.uber.org/zap at v1.27.0 that the
// zap model names.
package zap

type Field struct{}

type Logger struct{}

func (log *Logger) Fatal(msg string, fields ...Field) {}

type SugaredLogger struct{}

func (s *SugaredLogger) Fatal(args ...interface{}) {}

func (s *SugaredLogger) Fatalf(template string, args ...interface{}) {}

func (s *SugaredLogger) Fatalw(msg string, keysAndValues ...interface{}) {}

func (s *SugaredLogger) Fatalln(args ...interface{}) {}
