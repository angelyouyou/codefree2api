// openapi_dto_schema_edge_test.go 覆盖 schema 生成器的拒绝路径。
//
// 生成器宁可报错也不猜类型：契约里出现 any/chan/非 string 键的 map，必须在
// 单测阶段失败，而不是发布一份"看起来能生成"的错误 OpenAPI。

package api

import (
	"reflect"
	"strings"
	"testing"
)

type schemaNoJSONTag struct {
	A string
}

type schemaBadMapKey struct {
	M map[int]string `json:"m"`
}

type schemaAnyField struct {
	V any `json:"v"`
}

type schemaChanField struct {
	C chan int `json:"c"`
}

// buildOpenAPISchemas 对空名/重名/nil/重复类型都要拒绝。
func TestBuildOpenAPISchemasRejectsInvalidDefs(t *testing.T) {
	orig := openAPISchemaDefs
	t.Cleanup(func() { openAPISchemaDefs = orig })
	cases := []struct {
		name string
		defs []openAPISchemaDef
		want string
	}{
		{"空名", []openAPISchemaDef{{Name: "", Value: struct{}{}}}, "不能为空"},
		{"重名", []openAPISchemaDef{{Name: "A", Value: struct{}{}}, {Name: "A", Value: struct{ X int }{}}}, "重复注册"},
		{"nil 值", []openAPISchemaDef{{Name: "A", Value: nil}}, "不能是 nil"},
		{"重复类型", []openAPISchemaDef{{Name: "A", Value: struct{}{}}, {Name: "B", Value: struct{}{}}}, "重复注册为"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openAPISchemaDefs = tc.defs
			if _, err := buildOpenAPISchemas(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误 = %v，期望包含 %q", err, tc.want)
			}
		})
	}
}

// 不支持的 Kind / 缺 json 名 / map 键非 string 都在 schemaFor 层拒绝。
func TestSchemaGeneratorRejectsUnsupportedShapes(t *testing.T) {
	g := &schemaGenerator{names: map[reflect.Type]string{}, schema: map[string]any{}}
	if _, err := g.schemaFor(reflect.TypeOf(make(chan int)), false); err == nil {
		t.Fatal("chan 应被拒绝")
	}
	if _, err := g.schemaFor(reflect.TypeOf(schemaNoJSONTag{}), false); err == nil {
		t.Fatal("缺少 json 字段名应被拒绝")
	}
	if _, err := g.schemaFor(reflect.TypeOf(schemaBadMapKey{}), false); err == nil {
		t.Fatal("非 string map 键应被拒绝")
	}
	if _, err := g.schemaFor(reflect.TypeOf(schemaAnyField{}), false); err == nil {
		t.Fatal("any 字段应被拒绝")
	}
	if _, err := g.schemaFor(reflect.TypeOf(schemaChanField{}), false); err == nil {
		t.Fatal("chan 字段应被拒绝")
	}
	var slice []chan int
	if _, err := g.schemaFor(reflect.TypeOf(slice), false); err == nil {
		t.Fatal("数组元素错误应向上传播")
	}
	if _, err := g.schemaFor(reflect.TypeOf(map[string]chan int{}), false); err == nil {
		t.Fatal("map 值错误应向上传播")
	}
}

// openapi 标签只接受白名单键，且必须是非空 key=value。
func TestApplyOpenAPITagRejectsBadSyntax(t *testing.T) {
	prop := map[string]any{}
	for _, raw := range []string{"enum", "format=", "unknown=x"} {
		if err := applyOpenAPITag(prop, raw); err == nil {
			t.Fatalf("标签 %q 应被拒绝", raw)
		}
	}
	if err := applyOpenAPITag(prop, "enum=a|b;format=date-time"); err != nil {
		t.Fatalf("合法标签被拒绝：%v", err)
	}
	if prop["format"] != "date-time" {
		t.Fatalf("format 未写入：%+v", prop)
	}
}

// $ref 旁不能直接挂 nullable，必须包成 allOf。
func TestNullableSchemaWrapsRef(t *testing.T) {
	ref := map[string]any{"$ref": "#/components/schemas/A"}
	wrapped := nullableSchema(ref)
	if wrapped["nullable"] != true || len(wrapped["allOf"].([]any)) != 1 {
		t.Fatalf("引用包装 = %+v", wrapped)
	}
	plain := nullableSchema(map[string]any{"type": "string"})
	if plain["nullable"] != true || plain["type"] != "string" {
		t.Fatalf("普通类型 = %+v", plain)
	}
}
