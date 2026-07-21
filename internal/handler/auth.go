package handler

import (
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/api/idtoken"

	"go-mongo-demo/internal/auth"
	"go-mongo-demo/internal/model"
)

// loginRequest is the payload for POST /auth/login.
type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

// Login handles POST /auth/login — verifies email/password credentials for
// a "password" provider user and issues the same kind of JWT as
// /auth/google, so the frontend treats both flows identically.
func (h *Handler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var user model.User
	err := h.Users.FindOne(c.Request.Context(), bson.M{"email": req.Email, "provider": "password"}).Decode(&user)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
		return
	}

	token, err := auth.GenerateToken(user.ID, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "login successful", "token": token, "user": user})
}

// googleLoginRequest is the payload for POST /auth/google. The frontend
// obtains this id_token from Google's Sign-In SDK — the backend never talks
// to Google's OAuth consent screen directly.
type googleLoginRequest struct {
	IDToken string `json:"id_token" binding:"required"`
}

// GoogleLogin handles POST /auth/google — verifies a Google-issued ID token
// (checking its signature, expiry, and audience against GOOGLE_CLIENT_ID),
// then finds the matching user by Google subject ID or creates one if this
// is their first sign-in.
func (h *Handler) GoogleLogin(c *gin.Context) {
	var req googleLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	if clientID == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "GOOGLE_CLIENT_ID is not configured"})
		return
	}

	payload, err := idtoken.Validate(c.Request.Context(), req.IDToken, clientID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid google id token"})
		return
	}

	sub, _ := payload.Claims["sub"].(string)
	email, _ := payload.Claims["email"].(string)
	name, _ := payload.Claims["name"].(string)
	picture, _ := payload.Claims["picture"].(string)

	var user model.User
	err = h.Users.FindOne(c.Request.Context(), bson.M{"provider": "google", "provider_id": sub}).Decode(&user)
	if err == nil {
		token, err := auth.GenerateToken(user.ID, user.Role)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "login successful", "token": token, "user": user})
		return
	}

	user = model.User{
		Email:      email,
		Name:       name,
		AvatarURL:  picture,
		Provider:   "google",
		ProviderID: sub,
		Role:       model.RoleUser,
		CreatedAt:  time.Now(),
	}
	result, err := h.Users.InsertOne(c.Request.Context(), user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	user.ID = result.InsertedID.(bson.ObjectID)

	token, err := auth.GenerateToken(user.ID, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "account created via google", "token": token, "user": user})
}
