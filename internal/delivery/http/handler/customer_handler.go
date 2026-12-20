package handler

import (
	"strconv"
	"strings"

	"chawy-erp-api/internal/delivery/http/dto"
	domainCustomer "chawy-erp-api/internal/domain/customer"
	usecaseCustomer "chawy-erp-api/internal/usecase/customer"
	"chawy-erp-api/pkg/response"

	"github.com/gofiber/fiber/v2"
)

type CustomerHandler struct {
	usecase usecaseCustomer.Usecase
}

func NewCustomerHandler(usecase usecaseCustomer.Usecase) *CustomerHandler {
	return &CustomerHandler{usecase: usecase}
}

func (h *CustomerHandler) Create(c *fiber.Ctx) error {
	var req dto.CreateCustomerRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid request body")
	}

	if req.Name == "" {
		return response.BadRequest(c, "Customer name is required")
	}

	contactPerson := req.ContactPerson
	if contactPerson == "" && req.ContactPersonAlt != "" {
		contactPerson = req.ContactPersonAlt
	}

	taxID := req.TaxID
	if taxID == "" && req.TaxIDAlt != "" {
		taxID = req.TaxIDAlt
	}

	var createdBy *uint
	if uid, ok := c.Locals("userID").(uint); ok && uid > 0 {
		createdBy = &uid
	}

	result, err := h.usecase.Create(c.Context(), usecaseCustomer.CreateInput{
		Code:          req.Code,
		Name:          req.Name,
		ContactPerson: contactPerson,
		Phone:         req.Phone,
		Email:         req.Email,
		Address:       req.Address,
		Province:      req.Province,
		TaxID:         taxID,
		Logo:          req.Logo,
		Channel:       req.Channel,
		CreatedBy:     createdBy,
	})
	if err != nil {
		return err
	}

	return response.Created(c, dto.NewCustomerResponse(result), "Customer created successfully")
}

func (h *CustomerHandler) GetByID(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid customer ID")
	}

	result, err := h.usecase.GetByID(c.Context(), uint(id))
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewCustomerResponse(result))
}

func (h *CustomerHandler) List(c *fiber.Ctx) error {
	var bodyReq struct {
		Page    int    `json:"page"`
		Limit   int    `json:"limit"`
		Search  string `json:"search"`
		Channel string `json:"channel"`
		Status  string `json:"status"`
	}
	if c.Method() == fiber.MethodPost {
		_ = c.BodyParser(&bodyReq)
	}

	page := bodyReq.Page
	if page < 1 {
		page, _ = strconv.Atoi(c.Query("page", "1"))
	}
	if page < 1 {
		page = 1
	}

	limit := bodyReq.Limit
	if limit <= 0 {
		limit, _ = strconv.Atoi(c.Query("limit", "20"))
	}

	search := strings.TrimSpace(bodyReq.Search)
	if search == "" {
		search = c.Query("search", "")
	}

	channel := strings.TrimSpace(bodyReq.Channel)
	if channel == "" {
		channel = c.Query("channel", "")
	}

	status := strings.TrimSpace(bodyReq.Status)
	if status == "" {
		status = c.Query("status", "")
	}

	items, total, err := h.usecase.List(c.Context(), domainCustomer.Query{
		Search:  search,
		Channel: channel,
		Status:  status,
		Page:    page,
		Limit:   limit,
	})
	if err != nil {
		return err
	}

	return response.List(c, dto.NewCustomerResponses(items), page, limit, total)
}

func (h *CustomerHandler) Update(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid customer ID")
	}

	var req dto.UpdateCustomerRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid request body")
	}

	contactPerson := req.ContactPerson
	if contactPerson == "" && req.ContactPersonAlt != "" {
		contactPerson = req.ContactPersonAlt
	}

	taxID := req.TaxID
	if taxID == "" && req.TaxIDAlt != "" {
		taxID = req.TaxIDAlt
	}

	result, err := h.usecase.Update(c.Context(), uint(id), usecaseCustomer.UpdateInput{
		Name:          req.Name,
		ContactPerson: contactPerson,
		Phone:         req.Phone,
		Email:         req.Email,
		Address:       req.Address,
		Province:      req.Province,
		TaxID:         taxID,
		Logo:          req.Logo,
		Channel:       req.Channel,
		Status:        req.Status,
	})
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewCustomerResponse(result), "Customer updated successfully")
}

func (h *CustomerHandler) Delete(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid customer ID")
	}

	if err := h.usecase.Delete(c.Context(), uint(id)); err != nil {
		return err
	}

	return response.OK(c, nil, "Customer deleted successfully")
}
