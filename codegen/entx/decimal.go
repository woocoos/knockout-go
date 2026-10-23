package entx

import (
	"text/template"

	"entgo.io/contrib/entgql"
	"entgo.io/ent/entc"
	"entgo.io/ent/entc/gen"
	"entgo.io/ent/schema/field"
	"github.com/vektah/gqlparser/v2/ast"
)

// DecimalExtension 修正声明为fieldx.Decimal时, 验证器因此外部类型,无法识别,需要进行修正.
//
// 如 对于Decimal类型,默认生成为:
//
//	if v, ok := oc.mutation.OrderQty(); ok {
//		if err := order.OrderQtyValidator(v.String()); err != nil {
//			return &ValidationError{Name: "order_qty", err: fmt.Errorf(`ent: validator failed for field "Order.order_qty": %w`, err)}
//		}
//	}
//
// 验证器函数应修改为类型参数为decimal.Decimal:
//
//	if v, ok := oc.mutation.OrderQty(); ok {
//		if err := decimal.OrderQtyValidator(v); err != nil {
//			return &ValidationError{Name: "order_qty", err: fmt.Errorf(`ent: validator failed for field "Order.order_qty": %w`, err)}
//		}
//	}
//
// 组成: DecimalHook 将字段 Type.Type 数值化(时序约束见其注释), Func 的 isCustomerField
// 供 runtime/meta 模板修正验证器签名, Templates 为 runtime/meta/create/update 模板覆盖集.
type DecimalExtension struct {
	entc.DefaultExtension
}

func (DecimalExtension) Hooks() []gen.Hook {
	return []gen.Hook{
		DecimalHook(),
	}
}

func (DecimalExtension) Func() template.FuncMap {
	return template.FuncMap{
		// isCustomerField 判断字段是否为 shopspring decimal 的自定义数值 GoType,
		// 供 runtime/meta 模板把验证器签名从基本类型修正为 decimal.Decimal.
		"isCustomerField": func(f *gen.Field) bool {
			if !f.HasGoType() {
				return false
			}
			if f.Type.Numeric() && f.Type.RType != nil && f.Type.RType.PkgPath == "github.com/shopspring/decimal" {
				return true
			}
			return false
		},
	}
}

func (d DecimalExtension) Templates() []*gen.Template {
	return []*gen.Template{
		gen.MustParse(gen.NewTemplate("runtime").
			Funcs(d.Func()).
			ParseFS(_templates, "template/runtime.tmpl")),
		gen.MustParse(gen.NewTemplate("meta").
			Funcs(d.Func()).
			ParseFS(_templates, "template/meta.tmpl")),
		gen.MustParse(gen.NewTemplate("create").
			Funcs(d.Func()).
			ParseFS(_templates, "template/create.tmpl")),
		gen.MustParse(gen.NewTemplate("update").
			Funcs(d.Func()).
			ParseFS(_templates, "template/update.tmpl")),
	}
}

// DecimalHook 修正Decimal类型, 将类型修改为float64,以便将decimal.Decimal类型当成数值类型.
//
// 时序上不可省略: entc 的 validator 校验(checkField, entc/gen/type.go:1041)在 type 构建
// 期执行, 早于 hooks, 所以 fieldx.Decimal 的 schema 层基类型只能是 field.String
// (decimal.Decimal 为 struct GoType, 靠 Stringer() 通过 ConvertedToBasic 校验).
// 本 hook 在校验之后把 Type.Type 改写为 TypeFloat64, 使 Numeric()=true,
// SupportsMutationAdd()(Numeric+implementsAdder)成立才会生成 AddXxx(表达式 m.a.Add(b));
// 删除 hook 则 AddXxx 与数值谓词全部消失.
// 不可改用 field.Float 基类型替代本 hook: struct kind 不在 BasicType
// 的数值 kind 区间(reflect.Int..Float64), 有 validator 的字段被 entc 拒绝:
// "GoType decimal.Decimal must be converted to the basic float64 type for validators".
func DecimalHook() gen.Hook {
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			for _, nodes := range g.Nodes {
				for _, f := range nodes.Fields {
					if f.Type.RType != nil && f.Type.RType.String() == "decimal.Decimal" {
						f.Type.Type = field.TypeFloat64
					}
				}
			}
			return next.Generate(g)
		})
	}
}

// DecimalScalar 注册decimal.Decimal类型为GraphQL Scalar类型.
func DecimalScalar() entgql.SchemaHook {
	return func(graph *gen.Graph, schema *ast.Schema) error {
		if schema.Types["Decimal"] == nil {
			schema.Types["Decimal"] = &ast.Definition{
				Kind:        ast.Scalar,
				Name:        "Decimal",
				Description: "Arbitrary-precision fixed-point decimal numbers",
				Directives: ast.DirectiveList{&ast.Directive{
					Name:     "goModel",
					Location: ast.LocationObject,
					Arguments: ast.ArgumentList{
						{
							Name: "model",
							Value: &ast.Value{
								Kind: ast.StringValue,
								Raw:  "github.com/woocoos/knockout-go/ent/schemax/typex.Decimal",
							},
						},
					},
				}},
			}
		}
		return nil
	}
}
