package evaluator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type schemaEvaluator struct{}

func (schemaEvaluator) Name() string { return string(KindSchema) }

func (schemaEvaluator) Evaluate(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("schema evaluator: %w", err)
	}
	if len(bytes.TrimSpace(req.Rule.Schema)) == 0 {
		return Result{}, fmt.Errorf("%w: schema rule %q has no schema", ErrInvalidRule, req.Rule.ID)
	}
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(req.Rule.Schema))
	if err != nil {
		return Result{}, fmt.Errorf("%w: parse schema for rule %q: %w", ErrInvalidRule, req.Rule.ID, err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("rule.json", schemaDoc); err != nil {
		return Result{}, fmt.Errorf("%w: add schema resource for rule %q: %w", ErrInvalidRule, req.Rule.ID, err)
	}
	compiled, err := compiler.Compile("rule.json")
	if err != nil {
		return Result{}, fmt.Errorf("%w: compile schema for rule %q: %w", ErrInvalidRule, req.Rule.ID, err)
	}
	target, err := normalizeValue(selectTarget(req))
	if err != nil {
		return Result{}, fmt.Errorf("schema evaluator: normalize target for rule %q: %w", req.Rule.ID, err)
	}
	if err := compiled.Validate(target); err != nil {
		return Result{Passed: false, Evaluator: string(KindSchema), Message: "output does not match JSON Schema: " + err.Error()}, nil
	}
	return Result{Passed: true, Evaluator: string(KindSchema), Message: "JSON Schema matched"}, nil
}

type exactEvaluator struct{}

func (exactEvaluator) Name() string { return string(KindExact) }

func (exactEvaluator) Evaluate(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("exact evaluator: %w", err)
	}
	expected, err := normalizeValue(req.Rule.Expected)
	if err != nil {
		return Result{}, fmt.Errorf("%w: normalize expected value for rule %q: %w", ErrInvalidRule, req.Rule.ID, err)
	}
	actual, err := normalizeValue(selectTarget(req))
	if err != nil {
		return Result{}, fmt.Errorf("exact evaluator: normalize target for rule %q: %w", req.Rule.ID, err)
	}
	if reflect.DeepEqual(expected, actual) {
		return Result{Passed: true, Evaluator: string(KindExact), Message: "exact value matched"}, nil
	}
	return Result{Passed: false, Evaluator: string(KindExact), Message: "value did not match expected exact value"}, nil
}

type regexEvaluator struct{}

func (regexEvaluator) Name() string { return string(KindRegex) }

func (regexEvaluator) Evaluate(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("regex evaluator: %w", err)
	}
	if req.Rule.Pattern == "" {
		return Result{}, fmt.Errorf("%w: regex rule %q has no pattern", ErrInvalidRule, req.Rule.ID)
	}
	re, err := regexp.Compile(req.Rule.Pattern)
	if err != nil {
		return Result{}, fmt.Errorf("%w: compile pattern for rule %q: %w", ErrInvalidRule, req.Rule.ID, err)
	}
	target := selectTarget(req)
	text, ok := target.(string)
	if !ok {
		return Result{Passed: false, Evaluator: string(KindRegex), Message: "target is not a string"}, nil
	}
	if re.MatchString(text) {
		return Result{Passed: true, Evaluator: string(KindRegex), Message: "pattern matched"}, nil
	}
	return Result{Passed: false, Evaluator: string(KindRegex), Message: "pattern did not match"}, nil
}

type businessRuleEvaluator struct{}

func (businessRuleEvaluator) Name() string { return string(KindBusinessRule) }

func (businessRuleEvaluator) Evaluate(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("business rule evaluator: %w", err)
	}
	if len(req.Rule.Conditions) == 0 {
		return Result{}, fmt.Errorf("%w: business rule %q has no conditions", ErrInvalidRule, req.Rule.ID)
	}
	target, err := normalizeValue(selectTarget(req))
	if err != nil {
		return Result{}, fmt.Errorf("business rule evaluator: normalize target for rule %q: %w", req.Rule.ID, err)
	}
	for i, cond := range req.Rule.Conditions {
		passed, reason, err := evalCondition(target, cond)
		if err != nil {
			return Result{}, fmt.Errorf("%w: rule %q condition %d: %w", ErrInvalidRule, req.Rule.ID, i, err)
		}
		if !passed {
			return Result{
				Passed:    false,
				Evaluator: string(KindBusinessRule),
				Message:   fmt.Sprintf("condition %d (%s %s) failed: %s", i+1, cond.Path, cond.Op, reason),
			}, nil
		}
	}
	return Result{Passed: true, Evaluator: string(KindBusinessRule), Message: "all business-rule conditions passed"}, nil
}

func selectTarget(req Request) any {
	if req.Rule.Target == TargetInput {
		return req.Input
	}
	return req.Output
}

func normalizeValue(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	return doc, nil
}

func evalCondition(root any, cond Condition) (bool, string, error) {
	if strings.TrimSpace(cond.Path) == "" {
		return false, "", errors.New("empty path")
	}
	value, found := lookupPath(root, cond.Path)
	switch cond.Op {
	case "exists":
		if !found {
			return false, "path not found", nil
		}
		return true, "", nil
	case "not_exists":
		if found {
			return false, "path exists", nil
		}
		return true, "", nil
	case "eq":
		if !found {
			return false, "path not found", nil
		}
		expected, err := normalizeValue(cond.Value)
		if err != nil {
			return false, "", err
		}
		return reflect.DeepEqual(value, expected), "values differ", nil
	case "ne":
		if !found {
			return false, "path not found", nil
		}
		expected, err := normalizeValue(cond.Value)
		if err != nil {
			return false, "", err
		}
		return !reflect.DeepEqual(value, expected), "values are equal", nil
	case "gt", "gte", "lt", "lte":
		if !found {
			return false, "path not found", nil
		}
		return compareNumbers(value, cond.Value, cond.Op)
	case "contains":
		if !found {
			return false, "path not found", nil
		}
		return containsValue(value, cond.Value)
	case "in":
		if !found {
			return false, "path not found", nil
		}
		return valueInList(value, cond.Value)
	case "matches":
		if !found {
			return false, "path not found", nil
		}
		pattern, ok := cond.Value.(string)
		if !ok {
			return false, "", errors.New("matches operand must be a string")
		}
		text, ok := value.(string)
		if !ok {
			return false, "value is not a string", nil
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false, "", fmt.Errorf("compile pattern: %w", err)
		}
		return re.MatchString(text), "pattern did not match", nil
	default:
		return false, "", fmt.Errorf("unknown operator %q", cond.Op)
	}
}

func lookupPath(root any, path string) (any, bool) {
	current := root
	for _, segment := range strings.Split(path, ".") {
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			idx, err := strconv.Atoi(segment)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			current = node[idx]
		default:
			return nil, false
		}
	}
	return current, true
}

func compareNumbers(actual, operand any, op string) (bool, string, error) {
	a, ok := toNumber(actual)
	if !ok {
		return false, "value is not numeric", nil
	}
	expected, err := normalizeValue(operand)
	if err != nil {
		return false, "", err
	}
	b, ok := toNumber(expected)
	if !ok {
		return false, "", errors.New("comparison operand is not numeric")
	}
	switch op {
	case "gt":
		return a > b, fmt.Sprintf("%v is not greater than %v", a, b), nil
	case "gte":
		return a >= b, fmt.Sprintf("%v is not greater than or equal to %v", a, b), nil
	case "lt":
		return a < b, fmt.Sprintf("%v is not less than %v", a, b), nil
	default:
		return a <= b, fmt.Sprintf("%v is not less than or equal to %v", a, b), nil
	}
}

func toNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func containsValue(actual, operand any) (bool, string, error) {
	switch v := actual.(type) {
	case string:
		sub, ok := operand.(string)
		if !ok {
			return false, "", errors.New("contains operand must be a string for string targets")
		}
		return strings.Contains(v, sub), "substring not found", nil
	case []any:
		operandNorm, err := normalizeValue(operand)
		if err != nil {
			return false, "", err
		}
		for _, item := range v {
			if reflect.DeepEqual(item, operandNorm) {
				return true, "", nil
			}
		}
		return false, "item not present in array", nil
	default:
		return false, "value does not support contains", nil
	}
}

func valueInList(actual, operand any) (bool, string, error) {
	operandNorm, err := normalizeValue(operand)
	if err != nil {
		return false, "", err
	}
	items, ok := operandNorm.([]any)
	if !ok {
		return false, "", errors.New("in operand must be an array")
	}
	for _, item := range items {
		if reflect.DeepEqual(item, actual) {
			return true, "", nil
		}
	}
	return false, "value not present in allowed list", nil
}
