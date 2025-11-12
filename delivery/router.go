package delivery

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/abahernest/mobility-asset-financing/application"
	"github.com/abahernest/mobility-asset-financing/domain"
	"github.com/abahernest/mobility-asset-financing/pkg"
	"github.com/abahernest/mobility-asset-financing/utils"
	valid "github.com/asaskevich/govalidator"
	"github.com/gorilla/mux"
)

type Handler struct {
	usecase application.IApplication
}

func HttpRouter(usecase application.IApplication) *mux.Router {
	handler := &Handler{
		usecase: usecase,
	}

	router := mux.NewRouter()

	pkg.NewRequestValidator()

	router.HandleFunc("/api/v1/payments", handler.ProcessPayment).Methods("POST")
	router.HandleFunc("/api/v1/customers/{customer_id}/balance", handler.GetCustomerBalance).Methods("GET")

	// Health check
	router.HandleFunc("/health", handler.HealthCheck).Methods("GET")

	return router
}

// HealthCheck endpoint
func (h *Handler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	utils.RespondWithJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ProcessPayment handles the payment processing with idempotency
func (h *Handler) ProcessPayment(w http.ResponseWriter, r *http.Request) {
	var payload domain.PaymentPayload

	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		utils.RespondWithError(w, &utils.ErrorResponse{Status: http.StatusBadRequest, Message: "Invalid request payload", Err: err})
		return
	}

	// Validate payload
	_, err := valid.ValidateStruct(payload)
	if err != nil {
		utils.RespondWithError(w, &utils.ErrorResponse{
			Status:  http.StatusBadRequest,
			Message: strings.Split(err.Error(), ";")[0],
			Err:     err,
		})
		return
	}

	// Only process COMPLETE payments
	if payload.PaymentStatus != "COMPLETE" {
		utils.RespondWithError(w, &utils.ErrorResponse{Status: http.StatusBadRequest, Message: "Only COMPLETE payments are processed"})
		return
	}

	resp, err := h.usecase.ProcessPayment(r.Context(), &payload)
	if err != nil {
		utils.RespondWithError(w, err)
		return
	}

	utils.RespondWithJSON(w, http.StatusAccepted, resp)
}

// GetCustomerBalance retrieves customer's current balance
func (h *Handler) GetCustomerBalance(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	customerID := vars["customer_id"]

	if customerID == "" {
		utils.RespondWithError(w, &utils.ErrorResponse{Status: http.StatusBadRequest, Message: "customer_id is required"})
		return
	}

	resp, err := h.usecase.GetCustomer(r.Context(), customerID)
	if err != nil {
		utils.RespondWithError(w, err)
		return
	}

	if resp == nil {
		utils.RespondWithError(w, &utils.ErrorResponse{Status: http.StatusNotFound, Message: "Customer not found"})
		return
	}

	utils.RespondWithJSON(w, http.StatusOK, resp)
}
