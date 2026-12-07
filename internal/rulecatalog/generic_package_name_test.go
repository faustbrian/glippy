package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestGenericPackageNameReportsOncePerPackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rules\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "util", "a.go"), "package util\n\nvar A = 1\n")
	writeFixture(
		t,
		filepath.Join(root, "util", "b.go"),
		"// Package util holds helpers.\npackage util\n\nvar B = 2\n",
	)
	writeFixture(t, filepath.Join(root, "common", "c.go"), "package common\n")
	writeFixture(t, filepath.Join(root, "utilities", "d.go"), "package utilities\n")
	writeFixture(t, filepath.Join(root, "httputil", "e.go"), "package httputil\n")
	writeFixture(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n")
	result := runRulesInDirectory(t, root, "generic-package-name")
	reported := map[string]string{}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported[filepath.Base(file.Path)] = diagnostic.Message
			if diagnostic.MessageKey != "generic-package-name" ||
				diagnostic.Range.End - diagnostic.Range.Start !=
					len("package ") +
						len(filepath.Base(filepath.Dir(file.Path))) {
				t.Fatalf("generic-package-name diagnostic = %#v", diagnostic)
			}
		}
	}
	want := map[string]string{
		"a.go": "package name util says nothing about what the package provides",
		"c.go": "package name common says nothing about what the package provides",
		"d.go": "package name utilities says nothing about what the package provides",
	}
	if len(reported) != len(want) {
		t.Fatalf("generic-package-name reported %#v", reported)
	}
	for name, message := range want {
		if reported[name] != message {
			t.Fatalf("generic-package-name reported %#v", reported)
		}
	}
}

func TestGenericPackageNameHonorsConfiguredNames(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"generic-package-name",
		map[string]string{
			"sample.go": "package models\n",
			"sample_test.go": "package models\n",
		},
		map[string]rules.OptionValue{"names": rules.StringsOption([]string{"models"})},
	)
	if diagnostics := diagnosticsOf(result); len(diagnostics) != 1 {
		t.Fatalf("generic-package-name diagnostics = %#v", diagnostics)
	}
}

func TestGenericPackageNameRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewGenericPackageNameRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("generic-package-name accepted a missing context")
	}
}
