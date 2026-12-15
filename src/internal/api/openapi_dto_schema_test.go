// openapi_dto_schema_test.go 锁定反射生成器的最小规则集：
// 必填/可选、nullable、时间格式、枚举标签、map 值，以及“不支持类型必须报错”。
package api

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestOpenAPISchemaGeneratorRules 验证生成规则，而不是逐个 schema 复制期望值。
func TestOpenAPISchemaGeneratorRules(t *testing.T) {
	type sample struct {
		Required string            `json:"required"`
		Optional string            `json:"optional,omitempty"`
		NullPtr  *string           `json:"null_ptr"`
		When     time.Time         `json:"when"`
		Count    int64             `json:"count"`
		Ratio    float64           `json:"ratio"`
		Tags     []string          `json:"tags"`
		Meta     map[string]string `json:"meta"`
		AnyMap   map[string]any    `json:"any_map"`
		Mode     string            `json:"mode" openapi:"enum=auto|fixed"`
	}
	g := &schemaGenerator{names: map[reflect.Type]string{}, schema: map[string]any{}}
	got, err := g.schemaFor(reflect.TypeOf(sample{}), false)
	if err != nil {
		t.Fatal(err)
	}
	required := got["required"].([]string)
	if strings.Join(required, ",") != "required,null_ptr,when,count,ratio,tags,meta,any_map,mode" {
		t.Fatalf("required 不符：%v", required)
	}
	props := got["properties"].(map[string]any)
	if props["when"].(map[string]any)["format"] != "date-time" {
		t.Error("time.Time 应为 date-time")
	}
	if props["null_ptr"].(map[string]any)["nullable"] != true {
		t.Error("指针字段应 nullable")
	}
	if props["mode"].(map[string]any)["enum"] == nil {
		t.Error("openapi enum 标签未生效")
	}
	anyMap := props["any_map"].(map[string]any)
	if anyMap["additionalProperties"] != true {
		t.Error("map[string]any 应为 additionalProperties:true")
	}
}

// TestOpenAPISchemaGeneratorRejectsAny 防止宽泛类型被静默生成成 object。
func TestOpenAPISchemaGeneratorRejectsAny(t *testing.T) {
	type bad struct {
		Value any `json:"value"`
	}
	g := &schemaGenerator{names: map[reflect.Type]string{}, schema: map[string]any{}}
	if _, err := g.schemaFor(reflect.TypeOf(bad{}), false); err == nil {
		t.Fatal("any 字段应报错")
	}
}

// TestOpenAPISchemaGeneratorUsesRefs 验证嵌套已注册类型输出 $ref。
func TestOpenAPISchemaGeneratorUsesRefs(t *testing.T) {
	type child struct {
		ID string `json:"id"`
	}
	type parent struct {
		Child child `json:"child"`
	}
	g := &schemaGenerator{
		names:  map[reflect.Type]string{reflect.TypeOf(child{}): "Child"},
		schema: map[string]any{},
	}
	got, err := g.schemaFor(reflect.TypeOf(parent{}), false)
	if err != nil {
		t.Fatal(err)
	}
	ref := got["properties"].(map[string]any)["child"].(map[string]any)["$ref"]
	if ref != "#/components/schemas/Child" {
		t.Fatalf("嵌套类型应为 $ref，实际 %v", ref)
	}
}
