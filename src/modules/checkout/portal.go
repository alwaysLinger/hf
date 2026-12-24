package checkout

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	gql "github.com/graphql-go/graphql"
	"github.com/huangdijia/hyperf-go/src/constants"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/filesystem"
	"github.com/huangdijia/hyperf-go/src/graphql"
	"github.com/huangdijia/hyperf-go/src/translation"
	"github.com/huangdijia/hyperf-go/src/view"
	"github.com/huangdijia/hyperf-go/src/web"
)

type Portal struct {
	db       *sql.DB
	tenant   string
	endpoint graphql.Endpoint
}

type loaderKey struct{}
type orderLoader = graphql.Loader[string, map[string]any]

// This lab binds one tenant at startup. Never take a tenant from query input.
//
//hyperf:provide
func PortalForOrders(db *sql.DB) (*Portal, error) {
	p := &Portal{db: db, tenant: os.Getenv("HF_PORTAL_TENANT")}
	if p.tenant == "" {
		return p, nil
	}
	order := gql.NewObject(gql.ObjectConfig{Name: "Order", Fields: gql.Fields{
		"id": {Type: gql.NewNonNull(gql.String)}, "amount": {Type: gql.NewNonNull(gql.String)}, "note": {Type: gql.String},
	}})
	schema, err := gql.NewSchema(gql.SchemaConfig{Query: gql.NewObject(gql.ObjectConfig{Name: "Query", Fields: gql.Fields{
		"order": {Type: order, Args: gql.FieldConfigArgument{"id": {Type: gql.NewNonNull(gql.String)}}, Resolve: func(r gql.ResolveParams) (any, error) {
			id := r.Args["id"].(string)
			if !canonicalID(id) {
				return nil, errors.New("invalid order id")
			}
			return r.Context.Value(loaderKey{}).(*orderLoader).Load(id), nil
		}},
	}})})
	if err != nil {
		return nil, err
	}
	p.endpoint = graphql.Endpoint{Schema: schema, MaxBytes: 16 << 10, Prepare: func(ctx context.Context) context.Context {
		return context.WithValue(ctx, loaderKey{}, graphql.NewLoader(ctx, 64, p.load))
	}}
	return p, nil
}

func canonicalID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

var unavailable = errors.New("order lookup failed")

func (p *Portal) load(ctx context.Context, ids []string) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	if len(ids) == 0 {
		return out, nil
	}
	args := []any{p.tenant}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := p.db.QueryContext(ctx, "SELECT id,amount,note FROM m3_orders WHERE tenant=? AND id IN (?"+strings.Repeat(",?", len(ids)-1)+")", args...)
	if err != nil {
		return nil, unavailable
	}
	defer rows.Close()
	for rows.Next() {
		var id, amount string
		var note sql.NullString
		if err := rows.Scan(&id, &amount, &note); err != nil {
			return nil, unavailable
		}
		item := map[string]any{"id": id, "amount": amount, "note": nil}
		if note.Valid {
			item["note"] = note.String
		}
		out[id] = item
	}
	if rows.Err() != nil {
		return nil, unavailable
	}
	return out, nil
}

//hyperf:route POST /graphql
func QueryOrder(r *http.Request, p *Portal) (web.Response, error) {
	if p.tenant == "" {
		return web.Text(404, "not found"), nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	return p.endpoint.Handle(r.WithContext(ctx))
}

//hyperf:command receipt
func Receipt(ctx context.Context, args []string, p *Portal) (string, error) {
	if len(args) != 3 || p.tenant == "" || !canonicalID(args[0]) {
		return "", errors.New("set HF_PORTAL_TENANT and use shop receipt ID LOCALE DIRECTORY")
	}
	row, err := data.Read(ctx, p.db, args[0])
	if err != nil {
		return "", err
	}
	if row == nil || row.Tenant != p.tenant {
		return "", errors.New("order not found")
	}
	catalog := translation.New("en", map[string]map[string]string{"zh": {"order.receipt": "订单 :id"}, "en": {"order.receipt": "Order :id"}})
	codes := constants.New(map[int]string{1: "order.receipt"}, "order.unknown")
	title := catalog.Get(args[1], codes.Key(row.Version), map[string]string{"id": row.ID})
	renderer, err := view.New(map[string]string{"receipt": `<!doctype html><meta charset="utf-8"><title>{{.Title}}</title><h1>{{.Title}}</h1><p>{{.Order.Amount}}</p>{{with .Order.Note}}<p>{{.}}</p>{{end}}`})
	if err != nil {
		return "", err
	}
	html, err := renderer.Render("receipt", map[string]any{"Title": title, "Order": row})
	if err != nil {
		return "", err
	}
	disk, err := filesystem.NewLocal(args[2])
	if err != nil {
		return "", err
	}
	name := row.ID + ".html"
	err = disk.Put(ctx, name, strings.NewReader(html))
	if err = errors.Join(err, disk.Close()); err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]string{"file": name})
	return string(b), err
}
