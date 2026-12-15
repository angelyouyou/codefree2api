// openapi_dto_schema.go 从 handler DTO 反射生成 OpenAPI 3.0 Schema。
//
// 为什么不用现成的 schema 生成库：本项目的契约只需要结构体/指针/切片/map/时间这
// 几种类型，规则越少越容易解释；遇到不认识的类型直接报错，避免“生成器猜一个
// object 糊过去”再次制造 silent drift。
package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var (
	timeType       = reflect.TypeOf(time.Time{})
	rawMessageType = reflect.TypeOf(json.RawMessage{})
	emptyInterface = reflect.TypeOf((*any)(nil)).Elem()
)

// schemaGenerator 在一次 buildOpenAPISchemas 调用内维护“类型 → schema 名”索引。
//
// 索引先建全再生成，保证嵌套字段引用到声明顺序靠后的类型时也能拿到名字。
type schemaGenerator struct {
	names  map[reflect.Type]string
	schema map[string]any
}

// buildOpenAPISchemas 按注册表生成全部 components.schemas。
func buildOpenAPISchemas() (map[string]any, error) {
	g := &schemaGenerator{
		names:  make(map[reflect.Type]string, len(openAPISchemaDefs)),
		schema: make(map[string]any, len(openAPISchemaDefs)),
	}
	names := make(map[string]struct{}, len(openAPISchemaDefs))
	for _, def := range openAPISchemaDefs {
		if def.Name == "" {
			return nil, fmt.Errorf("schema 名不能为空")
		}
		if _, ok := names[def.Name]; ok {
			return nil, fmt.Errorf("schema 名 %s 重复注册", def.Name)
		}
		names[def.Name] = struct{}{}
		t := reflect.TypeOf(def.Value)
		if t == nil {
			return nil, fmt.Errorf("schema %s 的 Value 不能是 nil", def.Name)
		}
		if t.Kind() == reflect.Ptr {
			t = t.Elem()
		}
		if old, ok := g.names[t]; ok {
			return nil, fmt.Errorf("类型 %s 重复注册为 %s 和 %s", t, old, def.Name)
		}
		g.names[t] = def.Name
	}
	for _, def := range openAPISchemaDefs {
		t := reflect.TypeOf(def.Value)
		if t.Kind() == reflect.Ptr {
			t = t.Elem()
		}
		s, err := g.schemaFor(t, false)
		if err != nil {
			return nil, fmt.Errorf("生成 %s 失败：%w", def.Name, err)
		}
		g.schema[def.Name] = s
	}
	return g.schema, nil
}

// schemaFor 生成一个类型的 OpenAPI schema。
//
// nested 为真表示该类型出现在字段/元素位置，遇到已注册类型要输出 $ref；生成注册
// 类型本身时传 false，避免输出指向自己的引用。
// 已注册类型一律输出引用，让前端 generated 保留独立类型名。
func (g *schemaGenerator) schemaFor(t reflect.Type, nested bool) (map[string]any, error) {
	if t.Kind() == reflect.Ptr {
		return g.pointerSchema(t, nested)
	}
	if schema, ok := specialTypeSchema(t); ok {
		return schema, nil
	}
	if nested {
		if name, ok := g.names[t]; ok {
			return schemaRef(name), nil
		}
	}
	return g.kindSchema(t)
}

// pointerSchema 保留可空语义：先按元素类型生成，再统一加 nullable。
func (g *schemaGenerator) pointerSchema(t reflect.Type, nested bool) (map[string]any, error) {
	inner, err := g.schemaFor(t.Elem(), nested)
	if err != nil {
		return nil, err
	}
	return nullableSchema(inner), nil
}

// specialTypeSchema 处理不能按 Kind 归类的固定类型。
func specialTypeSchema(t reflect.Type) (map[string]any, bool) {
	switch t {
	case timeType:
		return map[string]any{"type": "string", "format": "date-time"}, true
	case rawMessageType:
		return map[string]any{"type": "object", "additionalProperties": true}, true
	default:
		return nil, false
	}
}

// kindSchema 按 reflect.Kind 分派到标量、数组、map 或结构体生成器。
func (g *schemaGenerator) kindSchema(t reflect.Type) (map[string]any, error) {
	switch t.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		return scalarSchema(t.Kind()), nil
	case reflect.Slice, reflect.Array:
		return g.arraySchema(t)
	case reflect.Map:
		return g.mapSchema(t)
	case reflect.Struct:
		return g.structSchema(t)
	case reflect.Interface:
		return nil, fmt.Errorf("字段类型 %s 过于宽泛，请改成显式 DTO 或 map[string]T", t)
	default:
		return nil, fmt.Errorf("不支持的类型 %s（kind=%s）", t, t.Kind())
	}
}

// scalarSchema 把基础 Kind 映射成 OpenAPI 标量类型。
func scalarSchema(kind reflect.Kind) map[string]any {
	switch kind {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int32:
		return map[string]any{"type": "integer"}
	case reflect.Int64:
		return map[string]any{"type": "integer", "format": "int64"}
	default:
		return map[string]any{"type": "number"}
	}
}

// arraySchema 生成数组 schema，元素按嵌套位置处理以保留 $ref。
func (g *schemaGenerator) arraySchema(t reflect.Type) (map[string]any, error) {
	items, err := g.schemaFor(t.Elem(), true)
	if err != nil {
		return nil, fmt.Errorf("数组元素：%w", err)
	}
	return map[string]any{"type": "array", "items": items}, nil
}

// mapSchema 只接受 string 键；map[string]any 直接展开为自由对象。
func (g *schemaGenerator) mapSchema(t reflect.Type) (map[string]any, error) {
	if t.Key().Kind() != reflect.String {
		return nil, fmt.Errorf("map 的键必须是 string，实际 %s", t.Key())
	}
	if t.Elem() == emptyInterface {
		return map[string]any{"type": "object", "additionalProperties": true}, nil
	}
	value, err := g.schemaFor(t.Elem(), true)
	if err != nil {
		return nil, fmt.Errorf("map 值：%w", err)
	}
	return map[string]any{"type": "object", "additionalProperties": value}, nil
}

// structSchema 把结构体字段转成 object schema；json 标签决定字段名与必填性。
func (g *schemaGenerator) structSchema(t reflect.Type) (map[string]any, error) {
	props := make(map[string]any, t.NumField())
	required := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" { // 未导出字段不参与 JSON。
			continue
		}
		tag := field.Tag.Get("json")
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if name == "" {
			return nil, fmt.Errorf("%s.%s 缺少 json 字段名", t.Name(), field.Name)
		}
		prop, err := g.schemaFor(field.Type, true)
		if err != nil {
			return nil, fmt.Errorf("%s.%s：%w", t.Name(), field.Name, err)
		}
		if err := applyOpenAPITag(prop, field.Tag.Get("openapi")); err != nil {
			return nil, fmt.Errorf("%s.%s：%w", t.Name(), field.Name, err)
		}
		props[name] = prop
		if !strings.Contains(","+opts+",", ",omitempty,") {
			required = append(required, name)
		}
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out, nil
}

// applyOpenAPITag 处理少量显式元数据，语法：`enum=a|b;format=date-time`。
//
// 只接受白名单键：拼错标签会直接让测试失败，而不是生成一份看似正常的错误契约。
func applyOpenAPITag(prop map[string]any, raw string) error {
	if raw == "" {
		return nil
	}
	for _, part := range strings.Split(raw, ";") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(value) == "" {
			return fmt.Errorf("openapi 标签格式错误：%q", part)
		}
		switch strings.TrimSpace(key) {
		case "enum":
			prop["enum"] = strings.Split(value, "|")
		case "format":
			prop["format"] = value
		default:
			return fmt.Errorf("不支持的 openapi 标签键：%s", key)
		}
	}
	return nil
}

// nullableSchema 给 schema 加 nullable。
//
// OpenAPI 3.0 不允许 $ref 旁边直接挂 sibling，统一包成 allOf；非引用类型直接加键。
func nullableSchema(schema map[string]any) map[string]any {
	if _, isRef := schema["$ref"]; isRef {
		return map[string]any{
			"allOf":    []any{schema},
			"nullable": true,
		}
	}
	schema["nullable"] = true
	return schema
}
