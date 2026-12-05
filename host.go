package tinyshot

import (
	"context"

	"github.com/samyfodil/wazy/component"
)

func hostImports(fetch *pageFetch) []component.Option {
	const host = "tinybrowser:browser/host@0.8.0"
	table := component.NewTypeTable()
	str := component.Prim("string")
	u64 := component.Prim("u64")
	header := table.Record("name", str, "value", str)
	request := table.Record(
		"id", u64, "owner", u64, "method", str, "url", str,
		"headers", table.List(header),
		"body", table.Option(table.List(component.Prim("u8"))),
		"timeout-ms", table.Option(u64), "max-body-bytes", u64,
	)
	prompt := table.Enum("alert", "confirm", "prompt")
	outcome := table.Variant(
		component.VariantCaseSpec{Name: "accepted", Type: table.Option(str)},
		component.VariantCaseSpec{Name: "dismissed"},
	)

	return []component.Option{
		component.WithImportCustom(host, "start-fetch", func(_ context.Context, args []component.Value) ([]component.Value, error) {
			if fetch == nil || len(fetch.pending) >= 256 {
				return []component.Value{false}, nil
			}
			fetch.pending = append(fetch.pending, args[0].([]component.Value))
			return []component.Value{true}, nil
		}, table.Func([]component.TypeRef{request}, component.Prim("bool")), table.Resolver()),
		component.WithImportCustom(host, "cancel-fetch", func(_ context.Context, args []component.Value) ([]component.Value, error) {
			if fetch != nil {
				fetch.cancel(args[0])
			}
			return nil, nil
		}, table.Func([]component.TypeRef{u64}, component.TypeRef{}), table.Resolver()),
		component.WithImportCustom(host, "user-prompt", func(context.Context, []component.Value) ([]component.Value, error) {
			return []component.Value{component.VariantValue{Disc: 1}}, nil
		}, table.Func([]component.TypeRef{u64, prompt, str, table.Option(str)}, outcome), table.Resolver()),
	}
}
