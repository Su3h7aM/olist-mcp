package main

import (
	"context"
	"fmt"

	"github.com/Su3h7aM/olist-mcp/tests/dashboarddemo/fixture"
	"github.com/Su3h7aM/olist-mcp/tests/demo"
)

func main() { demo.Main("Dashboard demo", run) }

func run(ctx context.Context) error {
	address, err := demo.Loopback("GATEWAY_DEMO_PORT")
	if err != nil {
		return err
	}
	database, err := demo.Loopback("GATEWAY_DEMO_DB_PORT")
	if err != nil {
		return err
	}
	env, err := demo.Open(ctx, demo.Options{
		DatabaseAddr: database, DatabaseName: "olist_dashboard_demo", WebAddr: address, APIAddr: "127.0.0.1:0",
	})
	if err != nil {
		return err
	}
	defer env.Close()
	tokens, err := fixture.Seed(ctx, env.Pool(), env.Store)
	if err != nil {
		return err
	}
	instance, err := env.Gateway()
	if err != nil {
		return err
	}
	fmt.Printf("Dashboard: %s\nTest username: %s\nTest password: %s\n", env.PublicURL, fixture.Username, fixture.Password)
	go traffic(ctx, "http://"+instance.APIAddr().String(), tokens)
	go fixture.KeepCurrent(ctx, env.Pool())
	return instance.Serve(ctx)
}
