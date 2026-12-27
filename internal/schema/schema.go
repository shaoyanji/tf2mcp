// Package schema turns declared parameters into JSON Schema and validates
// arguments against them. It performs no I/O.
package schema

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Type string

const (
	TypeEnum    Type = "enum"
	TypeInt     Type = "int"
	TypeBool    Type = "bool"
	TypePattern Type = "pattern"
	TypeString  Type = "string" // free string; needs operator opt-in
)

// MaxFreeStringBytes is the hard ceiling for free strings.
const MaxFreeStringBytes = 4096

type Code string

const (
	UndeclaredArg Code = "UNDECLARED_ARG"
	MissingArg    Code = "MISSING_ARG"
	WrongType     Code = "WRONG_TYPE"
	OutOfRange    Code = "OUT_OF_RANGE"
	NotInEnum     Code = "NOT_IN_ENUM"
	PatternMiss   Code = "PATTERN_MISMATCH"
	UnsafeValue   Code = "UNSAFE_VALUE"
	TooLong       Code = "TOO_LONG"
)

// Denial is a stable, machine-readable validation failure.
type Denial struct {
	Code  Code
	Param string
	Msg   string
}

func (d *Denial) Error() string { return fmt.Sprintf("%s: %s (%s)", d.Code, d.Msg, d.Param) }

type Param struct {
	Name        string
	Type        Type
	Description string
	Optional    bool
	Values      []string // enum
	Min, Max    *int64   // int (both required)
	Pattern     string   // RE2, whole-value match
	MaxLength   int      // pattern, and free string (<= MaxFreeStringBytes)
}

type compiled struct {
	Param
	re *regexp.Regexp
}

type Schema struct {
	params map[string]*compiled
	order  []string
}

// Result holds values ready to hand to the worker.
type Result struct {
	Vars map[string]string // Task vars (safe-charset values only)
	Env  map[string]string // TF2MCP_ARG_<NAME> free strings
}

var nameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

var reserved = map[string]bool{
	"CLI_ARGS": true, "CLI_ARGS_LIST": true, "CLI_FORCE": true, "CLI_SILENT": true,
	"CLI_VERBOSE": true, "CLI_OFFLINE": true, "CLI_ASSUME_YES": true,
	"TASK": true, "TASK_EXE": true, "TASK_VERSION": true, "ROOT_DIR": true, "ROOT_TASKFILE": true,
	"TASKFILE": true, "TASKFILE_DIR": true, "USER_WORKING_DIR": true, "ALIAS": true,
	"MATCH": true, "ITEM": true, "KEY": true, "CHECKSUM": true, "TIMESTAMP": true,
	"PATH": true, "HOME": true, "IFS": true, "BASH_ENV": true, "ENV": true, "SHELL": true,
	"PWD": true, "OLDPWD": true, "TMPDIR": true, "USER": true, "LOGNAME": true,
}

func reservedName(n string) bool {
	u := strings.ToUpper(n)
	return reserved[u] || strings.HasPrefix(u, "LD_") || strings.HasPrefix(u, "DYLD_") ||
		strings.HasPrefix(u, "TF2MCP_") || strings.HasPrefix(u, "TASK_") || strings.HasPrefix(u, "CLI_")
}

// SafeValue enforces the shared character policy for non-free strings.
func SafeValue(v string) *Denial {
	if v == "" {
		return &Denial{Code: UnsafeValue, Msg: "empty value"}
	}
	if strings.HasPrefix(v, "-") {
		return &Denial{Code: UnsafeValue, Msg: "value must not start with '-'"}
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_@%+=:,./-", c) >= 0:
		default:
			return &Denial{Code: UnsafeValue, Msg: "value contains a character outside [A-Za-z0-9_@%+=:,./-]"}
		}
	}
	for _, seg := range strings.Split(v, "/") {
		if seg == ".." {
			return &Denial{Code: UnsafeValue, Msg: "value contains a '..' path segment"}
		}
	}
	return nil
}

// Compile validates the declarations. allowFree names params the operator
// opted in as free strings. Any problem refuses the whole task.
func Compile(params []Param, allowFree map[string]bool) (*Schema, error) {
	s := &Schema{params: map[string]*compiled{}}
	for _, p := range params {
		if !nameRE.MatchString(p.Name) {
			return nil, fmt.Errorf("param %q: invalid name", p.Name)
		}
		if reservedName(p.Name) {
			return nil, fmt.Errorf("param %q: name shadows a Task special variable or sensitive environment name", p.Name)
		}
		if _, dup := s.params[p.Name]; dup {
			return nil, fmt.Errorf("param %q: duplicate", p.Name)
		}
		c := &compiled{Param: p}
		switch p.Type {
		case TypeEnum:
			if len(p.Values) == 0 {
				return nil, fmt.Errorf("param %q: enum needs values", p.Name)
			}
			for _, v := range p.Values {
				if d := SafeValue(v); d != nil {
					return nil, fmt.Errorf("param %q: enum value %q unsafe: %s", p.Name, v, d.Msg)
				}
			}
		case TypeInt:
			if p.Min == nil || p.Max == nil || *p.Min > *p.Max {
				return nil, fmt.Errorf("param %q: int needs min <= max", p.Name)
			}
		case TypeBool:
		case TypePattern:
			if p.MaxLength <= 0 || p.MaxLength > MaxFreeStringBytes {
				return nil, fmt.Errorf("param %q: pattern requires max_length in 1..%d", p.Name, MaxFreeStringBytes)
			}
			re, err := regexp.Compile(`\A(?:` + p.Pattern + `)\z`)
			if err != nil {
				return nil, fmt.Errorf("param %q: bad pattern: %v", p.Name, err)
			}
			c.re = re
		case TypeString:
			if !allowFree[p.Name] {
				return nil, fmt.Errorf("param %q: free string requires operator allow_free_strings entry", p.Name)
			}
			if c.MaxLength <= 0 || c.MaxLength > MaxFreeStringBytes {
				c.MaxLength = MaxFreeStringBytes
			}
		default:
			return nil, fmt.Errorf("param %q: unknown type %q", p.Name, p.Type)
		}
		s.params[p.Name] = c
		s.order = append(s.order, p.Name)
	}
	sort.Strings(s.order)
	return s, nil
}

func intOf(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if n != math.Trunc(n) || math.Abs(n) > 1<<53 {
			return 0, false
		}
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case interface{ Int64() (int64, error) }: // json.Number
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

// Validate checks args against the schema. It never mutates args.
func (s *Schema) Validate(args map[string]any) (*Result, error) {
	for k := range args {
		if _, ok := s.params[k]; !ok {
			return nil, &Denial{Code: UndeclaredArg, Param: k, Msg: "argument is not declared for this tool"}
		}
	}
	r := &Result{Vars: map[string]string{}, Env: map[string]string{}}
	for _, name := range s.order {
		p := s.params[name]
		v, present := args[name]
		if !present {
			if !p.Optional {
				return nil, &Denial{Code: MissingArg, Param: name, Msg: "required argument missing"}
			}
			continue
		}
		switch p.Type {
		case TypeBool:
			b, ok := v.(bool)
			if !ok {
				return nil, &Denial{Code: WrongType, Param: name, Msg: "expected JSON boolean"}
			}
			r.Vars[name] = strconv.FormatBool(b)
		case TypeInt:
			n, ok := intOf(v)
			if !ok {
				return nil, &Denial{Code: WrongType, Param: name, Msg: "expected JSON integer"}
			}
			if n < *p.Min || n > *p.Max {
				return nil, &Denial{Code: OutOfRange, Param: name, Msg: fmt.Sprintf("must be in %d..%d", *p.Min, *p.Max)}
			}
			r.Vars[name] = strconv.FormatInt(n, 10)
		case TypeEnum, TypePattern, TypeString:
			str, ok := v.(string)
			if !ok {
				return nil, &Denial{Code: WrongType, Param: name, Msg: "expected JSON string"}
			}
			if p.Type == TypeString {
				if len(str) > p.MaxLength {
					return nil, &Denial{Code: TooLong, Param: name, Msg: "free string too long"}
				}
				if strings.ContainsRune(str, 0) || strings.ContainsAny(str, "\n\r") || strings.Contains(str, "{{") || strings.Contains(str, "}}") {
					return nil, &Denial{Code: UnsafeValue, Param: name, Msg: "free string contains NUL, newline or template delimiters"}
				}
				r.Env["TF2MCP_ARG_"+name] = str
				continue
			}
			if p.Type == TypePattern && len(str) > p.MaxLength {
				return nil, &Denial{Code: TooLong, Param: name, Msg: "value exceeds max_length"}
			}
			if d := SafeValue(str); d != nil {
				d.Param = name
				return nil, d
			}
			if p.Type == TypeEnum {
				found := false
				for _, e := range p.Values {
					if e == str {
						found = true
					}
				}
				if !found {
					return nil, &Denial{Code: NotInEnum, Param: name, Msg: "value not in enum"}
				}
			} else if !p.re.MatchString(str) {
				return nil, &Denial{Code: PatternMiss, Param: name, Msg: "value does not match pattern"}
			}
			r.Vars[name] = str
		}
	}
	return r, nil
}

// JSONSchema returns the tool input schema. additionalProperties is always false.
func (s *Schema) JSONSchema() map[string]any {
	props := map[string]any{}
	req := []string{}
	for _, name := range s.order {
		p := s.params[name]
		m := map[string]any{}
		if p.Description != "" {
			m["description"] = p.Description
		}
		switch p.Type {
		case TypeBool:
			m["type"] = "boolean"
		case TypeInt:
			m["type"] = "integer"
			m["minimum"], m["maximum"] = *p.Min, *p.Max
		case TypeEnum:
			m["type"] = "string"
			m["enum"] = p.Values
		case TypePattern:
			m["type"] = "string"
			m["pattern"] = "^(?:" + p.Pattern + ")$"
			m["maxLength"] = p.MaxLength
		case TypeString:
			m["type"] = "string"
			m["maxLength"] = p.MaxLength
		}
		props[name] = m
		if !p.Optional {
			req = append(req, name)
		}
	}
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(req) > 0 {
		out["required"] = req
	}
	return out
}
