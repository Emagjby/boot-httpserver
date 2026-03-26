package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/emagjby/boot-httpserver/internal/database"
	"github.com/google/uuid"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

type apiConfig struct {
	fileServerHits atomic.Int32
	db             *database.Queries
	platform       string
}

type chirpRequest struct {
	Body   string `json:"body"`
	UserID string `json:"user_id"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type createUserRequest struct {
	Email string `json:"email"`
}

type userResponse struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Email     string `json:"email"`
}

type chirpResponse struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Body      string `json:"body"`
	UserID    string `json:"user_id"`
}

func databaseChirpToResponse(chirp database.Chirp) chirpResponse {
	return chirpResponse{
		ID:        chirp.ID.String(),
		CreatedAt: chirp.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		UpdatedAt: chirp.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Body:      chirp.Body,
		UserID:    chirp.UserID.String(),
	}
}

func cleanChirp(body string) string {
	profaneWords := map[string]struct{}{
		"kerfuffle": {},
		"sharbert":  {},
		"fornax":    {},
	}

	var cleaned strings.Builder
	for i := 0; i < len(body); {
		if unicode.IsSpace(rune(body[i])) {
			j := i + 1
			for j < len(body) && unicode.IsSpace(rune(body[j])) {
				j++
			}
			cleaned.WriteString(body[i:j])
			i = j
			continue
		}

		j := i + 1
		for j < len(body) && !unicode.IsSpace(rune(body[j])) {
			j++
		}

		word := body[i:j]
		if _, ok := profaneWords[strings.ToLower(word)]; ok {
			cleaned.WriteString("****")
		} else {
			cleaned.WriteString(word)
		}
		i = j
	}

	return cleaned.String()
}

func (c *apiConfig) middlewareMetricsIncrement(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.fileServerHits.Add(1)
		next.ServeHTTP(w, r)
	})
}

func readinessHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

func (c *apiConfig) metricsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	metrics := fmt.Sprintf(`
<html>
  <body>
    <h1>Welcome, Chirpy Admin</h1>
    <p>Chirpy has been visited %d times!</p>
  </body>
</html>
`, int(c.fileServerHits.Load()))
	w.Write([]byte(metrics))
}

func (c *apiConfig) resetMetricsHandler(w http.ResponseWriter, r *http.Request) {
	if c.platform != "dev" {
		respondWithJSON(w, http.StatusForbidden, errorResponse{Error: "Forbidden"})
		return
	}

	c.fileServerHits.Store(0)
	if err := c.db.DeleteAllUsers(r.Context()); err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	w.WriteHeader(http.StatusOK)
}

func respondWithJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(payload)
}

func (c *apiConfig) createUserHandler(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	user, err := c.db.CreateUser(r.Context(), req.Email)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusCreated, userResponse{
		ID:        user.ID.String(),
		CreatedAt: user.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		UpdatedAt: user.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Email:     user.Email,
	})
}

func (c *apiConfig) createChirpHandler(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	var req chirpRequest
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	if len(req.Body) > 140 {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Chirp is too long"})
		return
	}

	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	chirp, err := c.db.CreateChirp(r.Context(), database.CreateChirpParams{
		Body:   cleanChirp(req.Body),
		UserID: userID,
	})
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusCreated, databaseChirpToResponse(chirp))
}

func (c *apiConfig) getChirpsHandler(w http.ResponseWriter, r *http.Request) {
	chirps, err := c.db.GetChirps(r.Context())
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	resp := make([]chirpResponse, 0, len(chirps))
	for _, chirp := range chirps {
		resp = append(resp, databaseChirpToResponse(chirp))
	}

	respondWithJSON(w, http.StatusOK, resp)
}

func (c *apiConfig) getChirpHandler(w http.ResponseWriter, r *http.Request) {
	chirpID, err := uuid.Parse(r.PathValue("chirpID"))
	if err != nil {
		respondWithJSON(w, http.StatusNotFound, errorResponse{Error: "Not Found"})
		return
	}

	chirp, err := c.db.GetChirp(r.Context(), chirpID)
	if err != nil {
		if err == sql.ErrNoRows {
			respondWithJSON(w, http.StatusNotFound, errorResponse{Error: "Not Found"})
			return
		}

		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusOK, databaseChirpToResponse(chirp))
}

func main() {
	if err := godotenv.Load(); err != nil {
		log.Printf("warning: unable to load .env file: %v", err)
	}

	dbURL := os.Getenv("DB_URL")
	if dbURL == "" {
		dbURL = os.Getenv("DATABASE_URL")
	}
	if dbURL == "" {
		log.Fatal("DB_URL environment variable is not set")
	}

	platform := os.Getenv("PLATFORM")

	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	dbQueries := database.New(db)

	apiCfg := &apiConfig{}
	apiCfg.db = dbQueries
	apiCfg.platform = platform

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", readinessHandler)
	mux.HandleFunc("GET /api/chirps", apiCfg.getChirpsHandler)
	mux.HandleFunc("GET /api/chirps/{chirpID}", apiCfg.getChirpHandler)
	mux.HandleFunc("POST /api/users", apiCfg.createUserHandler)
	mux.HandleFunc("POST /api/chirps", apiCfg.createChirpHandler)
	mux.HandleFunc("POST /admin/reset", apiCfg.resetMetricsHandler)
	mux.HandleFunc("GET /admin/metrics", apiCfg.metricsHandler)
	mux.Handle("/app", apiCfg.middlewareMetricsIncrement(http.StripPrefix("/app", http.FileServer(http.Dir(".")))))
	mux.Handle("/app/assets/", apiCfg.middlewareMetricsIncrement(http.StripPrefix("/app/assets/", http.FileServer(http.Dir("./assets")))))

	server := http.Server{
		Addr:    ":8080",
		Handler: mux,
	}

	log.Fatal(server.ListenAndServe())
}
