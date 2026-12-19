package plugins

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// ClockPlugin sets the clock of the radio from the clock of the browser. The
// radio often has no network, so it cannot ask a time server.
type ClockPlugin struct{}

// Name returns the plugin identifier
func (p *ClockPlugin) Name() string {
	return "clock"
}

// Shutdown performs cleanup
func (p *ClockPlugin) Shutdown() error {
	return nil
}

// RegisterRoutes adds the plugin's HTTP routes
func (p *ClockPlugin) RegisterRoutes(app *fiber.App) {
	api := app.Group("/api/clock")

	api.Get("/", p.now)
	api.Post("/", p.set)
}

// now returns the time of the radio. The browser measures the way there and
// back, and knows from it how far this clock is ahead
func (p *ClockPlugin) now(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	return SendSuccess(c, fiber.Map{"ms": float64(time.Now().UnixMicro()) / 1000}, "")
}

// set takes the clock back by ahead_ms. linht-clock does it, for the
// battery-backed RTC too
func (p *ClockPlugin) set(c *fiber.Ctx) error {
	var req struct {
		AheadMs *float64 `json:"ahead_ms"`
	}
	if err := c.BodyParser(&req); err != nil || req.AheadMs == nil ||
		math.IsNaN(*req.AheadMs) || math.IsInf(*req.AheadMs, 0) {
		return SendErrorMessage(c, 400, "ahead_ms is missing")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := strconv.FormatFloat(*req.AheadMs/1000, 'f', 6, 64)
	out, err := exec.CommandContext(ctx, "linht-clock", "ahead", s).CombinedOutput()
	if err != nil {
		return SendError(c, 500, fmt.Errorf("the clock was not set: %s (%w)", strings.TrimSpace(string(out)), err))
	}
	return SendSuccess(c, nil, "Clock set")
}

// Register the plugin
func init() {
	Register("clock", func(config interface{}) (Plugin, error) {
		return &ClockPlugin{}, nil
	})
}
