package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/emagjby/boot-httpserver/internal/auth"
	"github.com/emagjby/boot-httpserver/internal/database"
	"github.com/google/uuid"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

type apiConfig struct {
	fileServerHits atomic.Int32
	db             *database.Queries
	platform       string
	jwtSecret      string
	polkaKey       string
}

type chirpRequest struct {
	Body string `json:"body"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type createUserRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type updateUserRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID          string `json:"id"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Email       string `json:"email"`
	IsChirpyRed bool   `json:"is_chirpy_red"`
}

type loginResponse struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	Email        string `json:"email"`
	IsChirpyRed  bool   `json:"is_chirpy_red"`
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
}

type tokenResponse struct {
	Token string `json:"token"`
}

type chirpResponse struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Body      string `json:"body"`
	UserID    string `json:"user_id"`
}

type polkaWebhookRequest struct {
	Event string `json:"event"`
	Data  struct {
		UserID string `json:"user_id"`
	} `json:"data"`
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

func databaseUserToResponse(user database.User) userResponse {
	return userResponse{
		ID:          user.ID.String(),
		CreatedAt:   formatTimestamp(user.CreatedAt),
		UpdatedAt:   formatTimestamp(user.UpdatedAt),
		Email:       user.Email,
		IsChirpyRed: user.IsChirpyRed,
	}
}

func formatTimestamp(timestamp time.Time) string {
	return timestamp.UTC().Format("2006-01-02T15:04:05Z")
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

	hashedPassword, err := auth.HashPassword(req.Password)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	user, err := c.db.CreateUser(r.Context(), database.CreateUserParams{
		Email:          req.Email,
		HashedPassword: hashedPassword,
	})
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusCreated, databaseUserToResponse(user))
}

func (c *apiConfig) loginHandler(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	user, err := c.db.GetUserByEmail(r.Context(), req.Email)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Incorrect email or password"})
		return
	}

	passwordMatches, err := auth.CheckPasswordHash(req.Password, user.HashedPassword)
	if err != nil || !passwordMatches {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Incorrect email or password"})
		return
	}

	token, err := auth.MakeJWT(user.ID, c.jwtSecret, time.Hour)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	refreshToken := auth.MakeRefreshToken()
	_, err = c.db.CreateRefreshToken(r.Context(), database.CreateRefreshTokenParams{
		Token:     refreshToken,
		UserID:    user.ID,
		ExpiresAt: time.Now().UTC().Add(60 * 24 * time.Hour),
	})
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusOK, loginResponse{
		ID:           user.ID.String(),
		CreatedAt:    formatTimestamp(user.CreatedAt),
		UpdatedAt:    formatTimestamp(user.UpdatedAt),
		Email:        user.Email,
		IsChirpyRed:  user.IsChirpyRed,
		Token:        token,
		RefreshToken: refreshToken,
	})
}

func (c *apiConfig) polkaWebhookHandler(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	if c.polkaKey != "" {
		apiKey, err := auth.GetAPIKey(r.Header)
		if err != nil || apiKey != c.polkaKey {
			respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
			return
		}
	}

	var req polkaWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	if req.Event != "user.upgraded" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	userID, err := uuid.Parse(req.Data.UserID)
	if err != nil {
		respondWithJSON(w, http.StatusNotFound, errorResponse{Error: "Not Found"})
		return
	}

	rowsAffected, err := c.db.UpgradeUserToChirpyRed(r.Context(), userID)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}
	if rowsAffected == 0 {
		respondWithJSON(w, http.StatusNotFound, errorResponse{Error: "Not Found"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (c *apiConfig) refreshHandler(w http.ResponseWriter, r *http.Request) {
	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	user, err := c.db.GetUserFromRefreshToken(r.Context(), refreshToken)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	token, err := auth.MakeJWT(user.ID, c.jwtSecret, time.Hour)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusOK, tokenResponse{Token: token})
}

func (c *apiConfig) revokeHandler(w http.ResponseWriter, r *http.Request) {
	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	if err := c.db.RevokeRefreshToken(r.Context(), refreshToken); err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (c *apiConfig) updateUserHandler(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	userID, err := auth.ValidateJWT(token, c.jwtSecret)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	var req updateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
		return
	}

	hashedPassword, err := auth.HashPassword(req.Password)
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	user, err := c.db.UpdateUser(r.Context(), database.UpdateUserParams{
		ID:             userID,
		Email:          req.Email,
		HashedPassword: hashedPassword,
	})
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	respondWithJSON(w, http.StatusOK, databaseUserToResponse(user))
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

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	userID, err := auth.ValidateJWT(token, c.jwtSecret)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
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
	authorID := r.URL.Query().Get("author_id")
	sortOrder := r.URL.Query().Get("sort")

	var (
		chirps []database.Chirp
		err    error
	)
	if authorID == "" {
		chirps, err = c.db.GetChirps(r.Context())
	} else {
		userID, parseErr := uuid.Parse(authorID)
		if parseErr != nil {
			respondWithJSON(w, http.StatusBadRequest, errorResponse{Error: "Something went wrong"})
			return
		}
		chirps, err = c.db.GetChirpsByAuthorID(r.Context(), userID)
	}
	if err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	if sortOrder == "desc" {
		sort.Slice(chirps, func(i, j int) bool {
			return chirps[i].CreatedAt.After(chirps[j].CreatedAt)
		})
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

func (c *apiConfig) deleteChirpHandler(w http.ResponseWriter, r *http.Request) {
	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

	userID, err := auth.ValidateJWT(token, c.jwtSecret)
	if err != nil {
		respondWithJSON(w, http.StatusUnauthorized, errorResponse{Error: "Unauthorized"})
		return
	}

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

	if chirp.UserID != userID {
		respondWithJSON(w, http.StatusForbidden, errorResponse{Error: "Forbidden"})
		return
	}

	if err := c.db.DeleteChirp(r.Context(), chirpID); err != nil {
		respondWithJSON(w, http.StatusInternalServerError, errorResponse{Error: "Something went wrong"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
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
	jwtSecret := os.Getenv("JWT_SECRET")
	polkaKey := os.Getenv("POLKA_KEY")
	if jwtSecret == "" {
		log.Fatal("JWT_SECRET environment variable is not set")
	}

	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	dbQueries := database.New(db)

	apiCfg := &apiConfig{}
	apiCfg.db = dbQueries
	apiCfg.platform = platform
	apiCfg.jwtSecret = jwtSecret
	apiCfg.polkaKey = polkaKey

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", readinessHandler)
	mux.HandleFunc("GET /api/chirps", apiCfg.getChirpsHandler)
	mux.HandleFunc("GET /api/chirps/{chirpID}", apiCfg.getChirpHandler)
	mux.HandleFunc("DELETE /api/chirps/{chirpID}", apiCfg.deleteChirpHandler)
	mux.HandleFunc("POST /api/login", apiCfg.loginHandler)
	mux.HandleFunc("POST /api/refresh", apiCfg.refreshHandler)
	mux.HandleFunc("POST /api/revoke", apiCfg.revokeHandler)
	mux.HandleFunc("POST /api/polka/webhooks", apiCfg.polkaWebhookHandler)
	mux.HandleFunc("POST /api/users", apiCfg.createUserHandler)
	mux.HandleFunc("PUT /api/users", apiCfg.updateUserHandler)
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
