package httpx

import (
	"fmt"
	"runtime/debug"

	"github.com/gofiber/fiber/v3"
)

func PanicHandler(_ fiber.Ctx, r any) error {
	return fmt.Errorf("recovered panic: %v\n%s", r, debug.Stack())
}
