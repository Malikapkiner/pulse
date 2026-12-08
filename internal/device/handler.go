package device

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type Handler struct {
	service *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{service: svc}
}

func (h *Handler) Register(r fiber.Router) {
	r.Post("/orgs/:orgID/devices", h.create)
}

func (h *Handler) create(c fiber.Ctx) error {
	orgID, err := uuid.Parse(c.Params("orgID"))
	if err != nil {
		return invalidInput("orgID must be a valid UUID")
	}

	var req createRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return invalidInput("request body must be valid JSON")
	}

	d, err := h.service.Create(c.Context(), orgID, req.Name, req.Platform)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(toResponse(d))
}
