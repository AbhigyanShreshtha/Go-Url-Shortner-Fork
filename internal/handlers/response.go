package handlers

import (
	"encoding/json"
	"net/http"

	"url-shortner/internal/models"
)

func writeSuccess(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, models.APIResponse{Data: data, Error: nil})
}

func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, models.APIResponse{Data: nil, Error: &models.APIError{Code: code, Message: message, Details: details}})
}

func writeJSON(w http.ResponseWriter, status int, payload models.APIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		http.Error(w, `{"data":null,"error":{"code":"encode_error","message":"failed to encode response"}}`, http.StatusInternalServerError)
	}
}
