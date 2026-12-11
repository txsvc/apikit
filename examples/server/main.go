package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/txsvc/apikit"
)

func main() {
	adminEmail := flag.String("admin-email", "", "admin email for first-boot bootstrap")
	resetToken := flag.Bool("reset-admin-token", false, "rotate the admin token")
	flag.Parse()

	cfg, err := apikit.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	database, err := apikit.OpenDatabase(cfg.Database.Path)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()

	if err := apikit.Bootstrap(context.Background(), database, apikit.BootstrapOptions{
		AdminEmail: *adminEmail,
		ResetToken: *resetToken,
	}); err != nil {
		if errors.Is(err, apikit.ErrBootstrapComplete) {
			fmt.Println(err)
			return
		}
		log.Fatal(err)
	}

	server := apikit.NewServer(cfg, func() error {
		return database.Ping(context.Background())
	})

	// Mount all built-in handlers (OAuth, users, orgs, keys, PATs).
	// Pass custom permissions to extend the PAT permission model.
	if err := server.MountHandlers(database,
		apikit.Permission{Resource: "widgets", Action: "read"},
		apikit.Permission{Resource: "widgets", Action: "create"},
	); err != nil {
		log.Fatal(err)
	}

	// Add your own routes on the same API group.
	api := server.APIGroup()
	api.GET("/hello", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{"message": "hello from your custom server"})
	})

	// Guard a route with a permission of your own. The check is the one
	// apikit's own handlers use: the admin token and every API key pass, a
	// personal access token passes only when it carries widgets:read, and
	// everyone else gets 403 with the error envelope. Return the error
	// unchanged; the server writes the answer.
	api.GET("/widgets", func(c echo.Context) error {
		if err := apikit.RequirePermission(c, "widgets", "read"); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, []map[string]string{
			{"id": "1", "name": "gear"},
			{"id": "2", "name": "sprocket"},
		})
	})

	if err := server.Start(); err != nil {
		log.Fatal(err)
	}
}
