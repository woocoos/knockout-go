package gentest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"entgo.io/ent/dialect/sql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/gin-gonic/gin"
	kjson "github.com/knadh/koanf/parsers/json"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/suite"
	"github.com/tsingsun/woocoo/pkg/gds"
	"github.com/woocoos/knockout-go/integration/gentest/ent"
	"github.com/woocoos/knockout-go/integration/gentest/ent/user"
	"github.com/woocoos/knockout-go/integration/helloapp/ent/migrate"
	"github.com/woocoos/knockout-go/pkg/middleware"
	"github.com/woocoos/knockout-go/pkg/pagination"

	_ "github.com/mattn/go-sqlite3"
	_ "github.com/woocoos/knockout-go/integration/gentest/ent/runtime"
)

type TestSuite struct {
	suite.Suite
	client           *ent.Client
	queryResolver    queryResolver
	mutationResolver mutationResolver
}

func (s *TestSuite) SetupSuite() {
	gin.SetMode(gin.ReleaseMode)
	dr, err := sql.Open("sqlite3", "file:ent?mode=memory&cache=shared&_fk=1")
	s.Require().NoError(err)
	s.client = ent.NewClient(ent.Driver(dr), ent.Debug())
	s.queryResolver = queryResolver{&Resolver{s.client}}
	s.mutationResolver = mutationResolver{&Resolver{s.client}}
	s.NoError(s.client.Schema.Create(context.Background(),
		migrate.WithForeignKeys(false)),
	)

}

func TestTestSuite(t *testing.T) {
	suite.Run(t, new(TestSuite))
}

func (s *TestSuite) refreshData() {
	_, _ = s.client.User.Delete().Exec(context.Background())
	_, _ = s.client.RefSchema.Delete().Exec(context.Background())
	builder := make([]*ent.UserCreate, 0)
	for i := 0; i < 20; i++ {
		row := s.client.User.Create()
		row.SetName("user" + strconv.Itoa(i)).Mutation().SetID(i + 1)
		builder = append(builder, row)
	}
	refBuilder := make([]*ent.RefSchemaCreate, 0)
	for i := 0; i < 20; i++ {
		row := s.client.RefSchema.Create()
		row.SetName("ref" + strconv.Itoa(i)).SetUserID(1) //  user1
		refBuilder = append(refBuilder, row)
	}

	s.NoError(s.client.User.CreateBulk(builder...).Exec(context.Background()))
	s.NoError(s.client.RefSchema.CreateBulk(refBuilder...).Exec(context.Background()))
}

func (s *TestSuite) TestUsers_SimplePagination() {
	s.refreshData()
	all := s.client.User.Query().AllX(context.Background())
	s.T().Log(all[0].ID, all[19].ID)
	s.Run("pagination after", func() {
		ctx, _ := gin.CreateTestContext(nil)
		users, err := s.queryResolver.Users(ctx, &ent.Cursor{ID: 2}, gds.Ptr(2), nil, nil, nil, nil)
		s.NoError(err)
		s.Len(users.Edges, 2)
		s.Equal(3, users.Edges[0].Node.ID)
		s.Equal(4, users.Edges[1].Node.ID)

	})

	s.Run("simple after", func() {
		ctx := pagination.WithSimplePagination(context.Background(), &pagination.SimplePagination{PageIndex: 3, CurrentIndex: 1})
		users, err := s.queryResolver.Users(ctx, &ent.Cursor{ID: 2}, gds.Ptr(2), nil, nil, nil, nil)
		s.NoError(err)
		s.Len(users.Edges, 2)
		s.Equal(5, users.Edges[0].Node.ID)
		s.Equal(6, users.Edges[1].Node.ID)

	})

	s.Run("pagination before", func() {
		ctx, _ := gin.CreateTestContext(nil)
		users, err := s.queryResolver.Users(ctx, nil, nil, &ent.Cursor{ID: 5}, gds.Ptr(2), nil, nil)
		s.NoError(err)
		s.Len(users.Edges, 2)
		s.Equal(3, users.Edges[0].Node.ID)
		s.Equal(4, users.Edges[1].Node.ID)

	})

	s.Run("simple before", func() {
		ctx := pagination.WithSimplePagination(context.Background(), &pagination.SimplePagination{PageIndex: 1, CurrentIndex: 3})
		// id < 5 order by id desc
		users, err := s.queryResolver.Users(ctx, nil, nil, &ent.Cursor{ID: 5}, gds.Ptr(2), nil, nil)
		s.NoError(err)
		s.Len(users.Edges, 2)
		s.Equal(1, users.Edges[0].Node.ID)
		s.Equal(2, users.Edges[1].Node.ID)
	})

	s.Run("empty cursor", func() {
		ctx := pagination.WithSimplePagination(context.Background(), &pagination.SimplePagination{PageIndex: 1, CurrentIndex: 3})
		// order by id desc
		users, err := s.queryResolver.Users(ctx, nil, nil, nil, gds.Ptr(2), nil, nil)
		s.NoError(err)
		s.Len(users.Edges, 2)
		s.Equal(17, users.Edges[0].Node.ID, "order by id desc default")
		s.Equal(18, users.Edges[1].Node.ID, "order by id desc default")
	})
}

// graphQLQueryToRequestBody 将 GraphQL 查询语句转换为 HTTP 请求体
func graphQLQueryToRequestBody(query string, variables map[string]any) (string, error) {
	requestBody := map[string]any{
		"query":     query,
		"variables": variables,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return "", err
	}
	return string(jsonData), nil
}

func (s *TestSuite) TestGlobalID() {
	id, err := ent.GlobalID("RefSchema", "1")
	s.Require().NoError(err)
	_, err = s.client.NoderEx(context.Background(), id)
	s.True(ent.IsNotFound(err))
}

func (s *TestSuite) TestNode() {
	s.refreshData()
	srv := handler.New(NewSchema(s.client))
	srv.AddTransport(transport.POST{})
	s.Run("node", func() {
		w := httptest.NewRecorder()
		id := base64.StdEncoding.EncodeToString([]byte("User:1"))
		gb, err := graphQLQueryToRequestBody(`
query user($id: GID!) {
	node(id: $id) {
    	... on User {
			id
			name
	    }
    }
}
`, map[string]any{"id": id})
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Contains(w.Body.String(), `{"id":"1","name":"user0"}`)
	})
	s.Run("node-ref", func() {
		qstr := `
query user($id: GID!) {
	node(id: $id) {
    	... on User {
			id
			refs(first:2) {
              edges {
                node {
                  name
                }
              }
            }
	    }
    }
}
`
		s.Run("no page", func() {
			w := httptest.NewRecorder()
			id := base64.StdEncoding.EncodeToString([]byte("User:1"))
			gb, err := graphQLQueryToRequestBody(qstr, map[string]any{"id": id})

			s.Require().NoError(err)
			bd := strings.NewReader(gb)
			r := httptest.NewRequest("POST", "/graphql/query", bd)
			r.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(w, r)
			kj := koanf.New(".")
			err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
			s.Require().NoError(err)
			s.Contains(w.Body.String(), `{"name":"ref0"}`)
			s.Len(kj.Slices("data.node.refs.edges"), 2)
		})
		s.Run("with page query", func() {
			srv := handler.New(NewSchema(s.client))
			srv.AddTransport(transport.POST{})
			srv.AroundResponses(middleware.SimplePagination())
			w := httptest.NewRecorder()
			id := base64.StdEncoding.EncodeToString([]byte("User:1"))
			gb, err := graphQLQueryToRequestBody(qstr, map[string]any{"id": id})

			s.Require().NoError(err)
			bd := strings.NewReader(gb)
			ctx, _ := gin.CreateTestContext(w)
			r := httptest.NewRequestWithContext(ctx, "POST", "/graphql/query?p=2", bd)
			ctx.Request = r
			r.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(w, r)
			kj := koanf.New(".")
			err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
			s.Require().NoError(err)
			s.Contains(w.Body.String(), `{"name":"ref2"}`)
			s.Contains(w.Body.String(), `{"name":"ref3"}`)
			s.Len(kj.Slices("data.node.refs.edges"), 2)
		})
	})
	s.Run("nodes", func() {
		w := httptest.NewRecorder()
		ids := []string{
			base64.StdEncoding.EncodeToString([]byte("User:1")),
			base64.StdEncoding.EncodeToString([]byte("User:2")),
		}
		gb, err := graphQLQueryToRequestBody(`
query user($ids: [GID!]!) {
	nodes(ids: $ids) {
    	... on User {
			id
			name
	    }
    }
}
`, map[string]any{"ids": ids})
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Contains(w.Body.String(), `{"id":"1","name":"user0"}`)
		s.Contains(w.Body.String(), `{"id":"2","name":"user1"}`)
	})
}

func (s *TestSuite) TestDecimal() {
	srv := handler.New(NewSchema(s.client))
	srv.AddTransport(transport.POST{})
	s.Run("Op", func() {
		s.NoError(s.client.User.Update().ClearMoney().Exec(context.Background()))
	})
	s.Run("normal", func() {
		w := httptest.NewRecorder()
		bd := strings.NewReader("{\"query\":\"mutation {\\n    createUser(name:\\\"test\\\",money: 11.123){\\n      name,money\\n  }\\n}\",\"variables\":{}}")
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)
		var ret struct {
			Data struct {
				CreateUser ent.User
			}
		}
		s.Require().NoError(json.Unmarshal(w.Body.Bytes(), &ret))
		s.Require().Equal("test", ret.Data.CreateUser.Name)
		s.Require().Equal(11.123, ret.Data.CreateUser.Money.InexactFloat64())
	})
	s.Run("decimal default", func() {
		w := httptest.NewRecorder()
		bd := strings.NewReader("{\"query\":\"mutation {\\n    createUser(name:\\\"test\\\"){\\n      name,money\\n  }\\n}\",\"variables\":{}}")
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)
		var ret struct {
			Data struct {
				CreateUser ent.User
			}
		}
		s.Require().NoError(json.Unmarshal(w.Body.Bytes(), &ret))
		s.Require().Equal(float64(2), ret.Data.CreateUser.Money.InexactFloat64())
		s.Run("decimal op", func() {
			err := s.client.User.Update().AddMoney(decimal.NewFromFloat(12.12)).Where(user.Name("test")).Exec(context.Background())
			s.Require().NoError(err)
			// REAL 列 SQL 加法读回验证: 读回旁路 ValueScanner(无 Round), 求和存在
			// 1-2 ULP 概率性偏移, 使用容差断言: 11.123+12.12→23.243, 2+12.12→14.12
			users, err := s.client.User.Query().Where(user.Name("test")).Order(user.ByID()).All(context.Background())
			s.Require().NoError(err)
			s.Require().Len(users, 2)
			exp := []float64{23.243, 14.12}
			for i, u := range users {
				s.Require().InDelta(exp[i], u.Money.InexactFloat64(), 1e-9)
			}
		})
	})
	s.Run("validate", func() {
		w := httptest.NewRecorder()
		bd := strings.NewReader("{\"query\":\"mutation {\\n    createUser(name:\\\"test\\\",money: 0.1123){\\n      name,money\\n  }\\n}\",\"variables\":{}}")
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)
		var ret struct {
			Errors []struct {
				Message string
			}
		}
		s.Require().NoError(json.Unmarshal(w.Body.Bytes(), &ret))
		s.Require().Contains(ret.Errors[0].Message, "value out of range")
	})
	// REAL 列的数值比较与排序验证: TEXT 列的字符串字典序与数值序不一致(如 '9.99' > '10'),
	// REAL 列保证谓词与 ORDER BY 在数值域正确. 数据集参考旧定稿 sqlite numeric compare.
	s.Run("gt lt", func() {
		ctx := context.Background()
		_, err := s.client.User.Delete().Exec(ctx)
		s.Require().NoError(err)
		low, high, mid := decimal.NewFromFloat(9.99), decimal.NewFromFloat(10.00), decimal.NewFromFloat(9.995)
		a, err := s.client.User.Create().SetName("cmp-a").SetMoney(low).Save(ctx)
		s.Require().NoError(err)
		b, err := s.client.User.Create().SetName("cmp-b").SetMoney(high).Save(ctx)
		s.Require().NoError(err)

		gt, err := s.client.User.Query().Where(user.MoneyGT(mid)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{b.ID}, gt)
		lt, err := s.client.User.Query().Where(user.MoneyLT(mid)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{a.ID}, lt)
		gte, err := s.client.User.Query().Where(user.MoneyGTE(high)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{b.ID}, gte)
		lte, err := s.client.User.Query().Where(user.MoneyLTE(low)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{a.ID}, lte)
		eq, err := s.client.User.Query().Where(user.MoneyEQ(high)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{b.ID}, eq)
		in, err := s.client.User.Query().Where(user.MoneyIn(low, high)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().ElementsMatch([]int{a.ID, b.ID}, in)
		notIn, err := s.client.User.Query().Where(user.MoneyNotIn(low)).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{b.ID}, notIn)
		// 排序: REAL 列原生数值序, TEXT 列字典序下会乱
		asc, err := s.client.User.Query().Order(user.ByMoney()).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{a.ID, b.ID}, asc)
		desc, err := s.client.User.Query().Order(user.ByMoney(sql.OrderDesc())).IDs(ctx)
		s.Require().NoError(err)
		s.Require().Equal([]int{b.ID, a.ID}, desc)
	})
	// SUM/AVG 聚合走 SQL double 域求和且读回旁路 ValueScanner(无 Round):
	// 正确舍入的求和结果与十进制期望仍可能差 1 ULP(如 9.99+10 读回 19.990000000000002),
	// 断言使用容差, decimal 类型扫描验证的是应用侧聚合取数路径.
	s.Run("sum avg", func() {
		ctx := context.Background()
		var sums []*decimal.Decimal
		err := s.client.User.Query().Aggregate(ent.Sum(user.FieldMoney)).Scan(ctx, &sums)
		s.Require().NoError(err)
		s.Require().Len(sums, 1)
		s.Require().InDelta(19.99, sums[0].InexactFloat64(), 1e-9)
		var means []*decimal.Decimal
		err = s.client.User.Query().Aggregate(ent.Mean(user.FieldMoney)).Scan(ctx, &means)
		s.Require().NoError(err)
		s.Require().Len(means, 1)
		s.Require().InDelta(9.995, means[0].InexactFloat64(), 1e-9)
	})
}

func (s *TestSuite) TestFile() {
	srv := handler.New(NewSchema(s.client))
	srv.AddTransport(transport.POST{})
	s.Run("ent", func() {
		s.NoError(s.client.User.Create().SetID(999).SetName("filetest").SetAvatar("test").Exec(context.Background()))
		err := s.client.User.UpdateOneID(999).SetAvatar(strings.Repeat("a", 256)).Exec(context.Background())
		s.True(ent.IsValidationError(err))
	})
}

func (s *TestSuite) TestResolverPlugin() {
	s.Run("CreateUser", func() {
		s.NotPanics(func() {
			_, _ = s.mutationResolver.CreateUser(ent.NewContext(context.Background(), s.mutationResolver.client), "empty", gds.Ptr(decimal.NewFromFloat(1.1)))
		})
	})
	s.Run("CreateUserByInput", func() {
		s.NotPanics(func() {
			_, _ = s.mutationResolver.CreateUserByInput(ent.NewContext(context.Background(), s.mutationResolver.client), ent.CreateUserInput{
				Name: "test",
			})
		})
	})
	s.Run("DeleteUser1", func() {
		s.NotPanics(func() {
			defer func() {
				e := recover()
				s.Equal(DeleteUser1Panic, e)
			}()
			_, _ = s.mutationResolver.DeleteUser1(ent.NewContext(context.Background(), s.mutationResolver.client), 1)
		})
	})
}

// TestWorkerLimit tests the worker_limit configuration in gqlgen.yml.
// The worker_limit is used to limit concurrent goroutine processing in list marshaling.
// In gqlgen.yml, worker_limit is set to 3, which generates semaphore.NewWeighted(3) in generated.go.
func (s *TestSuite) TestWorkerLimit() {
	s.refreshData()
	srv := handler.New(NewSchema(s.client))
	srv.AddTransport(transport.POST{})

	s.Run("nodes query with multiple IDs", func() {
		w := httptest.NewRecorder()
		// Query multiple nodes to trigger the worker_limit semaphore logic
		ids := make([]string, 10)
		for i := 0; i < 10; i++ {
			ids[i] = base64.StdEncoding.EncodeToString([]byte("User:" + strconv.Itoa(i+1)))
		}
		gb, err := graphQLQueryToRequestBody(`
query users($ids: [GID!]!) {
	nodes(ids: $ids) {
    	... on User {
			id
			name
	    }
    }
}
`, map[string]any{"ids": ids})
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)

		kj := koanf.New(".")
		err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
		s.Require().NoError(err)

		nodes := kj.Slices("data.nodes")
		s.Len(nodes, 10, "should return 10 nodes")
	})

	s.Run("users query with pagination", func() {
		w := httptest.NewRecorder()
		gb, err := graphQLQueryToRequestBody(`
query {
	users(first: 20) {
		edges {
			node {
				id
				name
			}
		}
		pageInfo {
			hasNextPage
		}
		totalCount
	}
}
`, nil)
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)

		kj := koanf.New(".")
		err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
		s.Require().NoError(err)

		edges := kj.Slices("data.users.edges")
		s.Len(edges, 20, "should return 20 edges")
		s.Equal(float64(20), kj.Get("data.users.totalCount"))
	})

	s.Run("users query with last parameter", func() {
		w := httptest.NewRecorder()
		gb, err := graphQLQueryToRequestBody(`
query {
	users(last: 5) {
		edges {
			node {
				id
				name
			}
		}
		pageInfo {
			hasPreviousPage
		}
		totalCount
	}
}
`, nil)
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)

		kj := koanf.New(".")
		err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
		s.Require().NoError(err)

		edges := kj.Slices("data.users.edges")
		s.Len(edges, 5, "should return 5 edges")
		s.Equal(true, kj.Get("data.users.pageInfo.hasPreviousPage"))
	})

	s.Run("multiple queries in single request", func() {
		// This test verifies worker_limit works correctly when multiple list queries
		// are executed concurrently in a single GraphQL request
		w := httptest.NewRecorder()
		gb, err := graphQLQueryToRequestBody(`
query {
	users1: users(first: 5) {
		edges {
			node {
				id
				name
			}
		}
		totalCount
	}
	users2: users(first: 10) {
		edges {
			node {
				id
				name
			}
		}
		totalCount
	}
	users3: users(last: 3) {
		edges {
			node {
				id
				name
			}
		}
		totalCount
	}
}
`, nil)
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)

		kj := koanf.New(".")
		err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
		s.Require().NoError(err)

		// Verify users1
		edges1 := kj.Slices("data.users1.edges")
		s.Len(edges1, 5, "users1 should return 5 edges")
		s.Equal(float64(20), kj.Get("data.users1.totalCount"))

		// Verify users2
		edges2 := kj.Slices("data.users2.edges")
		s.Len(edges2, 10, "users2 should return 10 edges")
		s.Equal(float64(20), kj.Get("data.users2.totalCount"))

		// Verify users3
		edges3 := kj.Slices("data.users3.edges")
		s.Len(edges3, 3, "users3 should return 3 edges")
		s.Equal(float64(20), kj.Get("data.users3.totalCount"))
	})

	s.Run("more than worker_limit queries in single request", func() {
		// This test verifies worker_limit (3) works correctly when more than 3
		// list queries are executed concurrently in a single GraphQL request.
		// The semaphore should properly queue and process all queries without deadlock.
		w := httptest.NewRecorder()
		gb, err := graphQLQueryToRequestBody(`
query {
	users1: users(first: 3) {
		edges { node { id name } }
		totalCount
	}
	users2: users(first: 4) {
		edges { node { id name } }
		totalCount
	}
	users3: users(first: 5) {
		edges { node { id name } }
		totalCount
	}
	users4: users(first: 6) {
		edges { node { id name } }
		totalCount
	}
	users5: users(last: 2) {
		edges { node { id name } }
		totalCount
	}
}
`, nil)
		s.Require().NoError(err)
		bd := strings.NewReader(gb)
		r := httptest.NewRequest("POST", "/graphql/query", bd)
		r.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(w, r)
		s.Require().Equal(200, w.Code)

		kj := koanf.New(".")
		err = kj.Load(rawbytes.Provider(w.Body.Bytes()), kjson.Parser())
		s.Require().NoError(err)

		// Verify all 5 queries returned correct results
		s.Len(kj.Slices("data.users1.edges"), 3, "users1 should return 3 edges")
		s.Equal(float64(20), kj.Get("data.users1.totalCount"))

		s.Len(kj.Slices("data.users2.edges"), 4, "users2 should return 4 edges")
		s.Equal(float64(20), kj.Get("data.users2.totalCount"))

		s.Len(kj.Slices("data.users3.edges"), 5, "users3 should return 5 edges")
		s.Equal(float64(20), kj.Get("data.users3.totalCount"))

		s.Len(kj.Slices("data.users4.edges"), 6, "users4 should return 6 edges")
		s.Equal(float64(20), kj.Get("data.users4.totalCount"))

		s.Len(kj.Slices("data.users5.edges"), 2, "users5 should return 2 edges")
		s.Equal(float64(20), kj.Get("data.users5.totalCount"))
	})
}
