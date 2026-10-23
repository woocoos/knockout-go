package fieldx

import (
	"errors"
	"fmt"

	"entgo.io/contrib/entgql"
	"entgo.io/ent/dialect"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"github.com/shopspring/decimal"
)

// Decimal returns a new decimal field with type github.com/shopspring/decimal.
//
// sqlite 使用限制(列类型由 Precision 声明为 REAL, 即 IEEE 754 double):
//
//  1. **必须调用 Precision**: 未调用时无 SchemaType, sqlite 列按基类型映射为 TEXT,
//     回到字符串字典序比较问题; Precision 声明 REAL 列并确定精度 scale.
//  2. **精度上限**: double 可靠精度 15 位有效数字, Precision 的 p+s 建议不超过 15
//     (如 DECIMAL(10,6) 即 10 位); 超出部分写入即被 strtod 舍入, 不做生成期拒绝.
//  3. **SQL 加法与聚合的 ULP 残留**: COALESCE(col,0)+? 与 SUM 在 double 域求和, 结果与
//     十进制期望可能差 1-2 ULP(如 9.99+10 读回 19.990000000000002), 且偏差每轮不归零.
//     此类值禁止 decimal.Equal 精确比较, 须先 decimal.Round(scale) 或使用容差;
//     精度敏感场景改用应用层 decimal.Add 读改写.
//  4. **初始写入往返精确**: SetDecimalFieldXXX 的值经文本→strtod→读回 NewFromFloat 最短表示,
//     与原值一致; 偏差仅在 SQL 侧运算(加法/聚合)后产生.
//  5. **其他方言无此限制**: mysql/pg 的 DECIMAL 为二进制定点存储+文本 wire 传输,
//     全链精确(含 SUM 十进制求和); 混合部署时精度承诺以 sqlite 为准.
//  6. **存量迁移**: 已有 TEXT 列改 REAL 需重建表(sqlite 不支持改列类型).
func Decimal(name string) *decimalBuilder {
	b := &decimalBuilder{&field.Descriptor{
		Name: name,
	}}
	// See DecimalHook why use String
	ot := field.String("decimal-tmp").GoType(decimal.Decimal{})
	b.desc.Info = ot.Descriptor().Info
	b.desc.Err = ot.Descriptor().Err
	b.desc.SchemaType = ot.Descriptor().SchemaType
	b.desc.Annotations = append(b.desc.Annotations, entgql.Type("Decimal"))
	return b
}

// decimalBuilder is the builder for decimal field.
//
// Testing in integration/gentest/ent/schema/user.go
type decimalBuilder struct {
	desc *field.Descriptor
}

// Precision sets the precision and scale of the decimal field, 按方言声明列类型:
// mysql/pg 为 DECIMAL(p,s), sqlite 为 REAL(IEEE 754 double).
//
// sqlite 列型的候选方案总结(2026-10-24 实验与评估后定案 REAL; mysql/pg 的 DECIMAL
// 全链精确不受本节取舍影响):
//
// 1. **TEXT(旧方案, 否决)**: 十进制文本存储精确且 SQL 加法每轮 %.15g 归零不累积,
//    但字符串字典序与数值序不一致('9.99'>'10' 恒真),
//    GT/LT/GTE/LTE/ORDER BY/MIN/MAX 全部返回错误结果.
// 2. **REAL(定案)**: 比较与排序在数值域执行; 加法/聚合的求和结果与十进制期望
//    可能差 1-2 ULP 且每轮不归零, 读回经 NewFromFloat 最短表示保留该偏差,
//    精确比较须应用层 Round(scale) 或容差.
// 3. **INT 统一整型(否决)**: 值 ×10^scale 以 int64 存储(BIGINT/INTEGER),
//    加法/比较/聚合全方言精确; 否决原因: mysql/pg 列型变 BIGINT 失去 DECIMAL
//    语义与可读性 — 生产方言 DECIMAL 全链精确无需改造, 成本落生产收益只兑现测试方言.
// 4. **定宽文本(否决)**: 正数补零后字典序=数值序且精度无上限, 但负数需偏移编码,
//    且 SQL 加法结果 %.15g 存回破坏定宽格式, 加法被迫应用层化.
func (b *decimalBuilder) Precision(precision, scale int) *decimalBuilder {
	b.SchemaType(map[string]string{
		dialect.MySQL:    fmt.Sprintf("DECIMAL(%d,%d)", precision, scale),
		dialect.SQLite:   fmt.Sprintf("REAL"),
		dialect.Postgres: fmt.Sprintf("DECIMAL(%d,%d)", precision, scale),
	})
	return b
}

func (b *decimalBuilder) Unique() *decimalBuilder {
	b.desc.Unique = true
	return b
}

func (b *decimalBuilder) Range(i, j decimal.Decimal) *decimalBuilder {
	b.desc.Validators = append(b.desc.Validators, func(v decimal.Decimal) error {
		if v.Cmp(i) == -1 || v.Cmp(j) == 1 {
			return errors.New("value out of range")
		}
		return nil
	})
	return b
}

func (b *decimalBuilder) Min(i decimal.Decimal) *decimalBuilder {
	b.desc.Validators = append(b.desc.Validators, func(v decimal.Decimal) error {
		if v.Cmp(i) == -1 {
			return errors.New("value out of range")
		}
		return nil
	})
	return b
}

func (b *decimalBuilder) Max(i decimal.Decimal) *decimalBuilder {
	b.desc.Validators = append(b.desc.Validators, func(v decimal.Decimal) error {
		if v.Cmp(i) == 1 {
			return errors.New("value out of range")
		}
		return nil
	})
	return b
}

// Default sets the default value of the field.
func (b *decimalBuilder) Default(d float64) *decimalBuilder {
	b.desc.Default = func() decimal.Decimal {
		return decimal.NewFromFloat(d)
	}
	return b
}

// Nillable indicates that this field is a nillable.
// Unlike "Optional" only fields, "Nillable" fields are pointers in the generated struct.
func (b *decimalBuilder) Nillable() *decimalBuilder {
	b.desc.Nillable = true
	return b
}

// Comment sets the comment of the field.
func (b *decimalBuilder) Comment(c string) *decimalBuilder {
	b.desc.Comment = c
	return b
}

// Optional indicates that this field is optional on create.
// Unlike edges, fields are required by default.
func (b *decimalBuilder) Optional() *decimalBuilder {
	b.desc.Optional = true
	return b
}

// Immutable indicates that this field cannot be updated.
func (b *decimalBuilder) Immutable() *decimalBuilder {
	b.desc.Immutable = true
	return b
}

// StructTag sets the struct tag of the field.
func (b *decimalBuilder) StructTag(s string) *decimalBuilder {
	b.desc.Tag = s
	return b
}

// Validate adds a validator for this field. Operation fails if the validation fails.
func (b *decimalBuilder) Validate(fn func(d decimal.Decimal) error) *decimalBuilder {
	b.desc.Validators = append(b.desc.Validators, fn)
	return b
}

// StorageKey sets the storage key of the field.
// In SQL dialects is the column name and Gremlin is the property.
func (b *decimalBuilder) StorageKey(key string) *decimalBuilder {
	b.desc.StorageKey = key
	return b
}

func (b *decimalBuilder) SchemaType(types map[string]string) *decimalBuilder {
	b.desc.SchemaType = types
	return b
}

func (b *decimalBuilder) Annotations(annotations ...schema.Annotation) *decimalBuilder {
	b.desc.Annotations = append(b.desc.Annotations, annotations...)
	return b
}

// Descriptor implements the ent.Field interface by returning its descriptor.
func (b *decimalBuilder) Descriptor() *field.Descriptor {
	return b.desc
}
