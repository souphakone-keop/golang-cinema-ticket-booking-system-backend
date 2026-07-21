package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/crypto/bcrypt"

	"go-mongo-demo/internal/auth"
	"go-mongo-demo/internal/model"
)

// createUserRequest is the payload for POST /users. Password arrives as
// plaintext over HTTPS and is hashed before anything touches MongoDB, so
// the raw value never gets persisted.
type createUserRequest struct {
	Email     string `json:"email" binding:"required,email"`
	Name      string `json:"name" binding:"required"`
	AvatarURL string `json:"avatar_url"`
	Password  string `json:"password" binding:"required,min=8"`
}

// CreateUser handles POST /users — creates a new user document in MongoDB,
// hashing the submitted password with bcrypt before storing it. Role is
// always USER: self-signup must never let a client grant itself ADMIN.
// Promoting a user to ADMIN has to happen out-of-band (e.g. directly in the
// database by someone who already has admin access).
func (h *Handler) CreateUser(c *gin.Context) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	user := model.User{
		Email:        req.Email,
		Name:         req.Name,
		AvatarURL:    req.AvatarURL,
		Provider:     "password",
		PasswordHash: string(hash),
		Role:         model.RoleUser,
		CreatedAt:    time.Now(),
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
	c.JSON(http.StatusCreated, gin.H{"message": "user created successfully", "token": token, "user": user})
}

// ListUsers handles GET /users — returns all user documents from MongoDB.
func (h *Handler) ListUsers(c *gin.Context) {
	cursor, err := h.Users.Find(c.Request.Context(), bson.M{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var users []model.User
	if err := cursor.All(c.Request.Context(), &users); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": users})
}

// GetUser handles GET /users/:id — returns a single user document by ID.
func (h *Handler) GetUser(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user id"})
		return
	}

	var user model.User
	if err := h.Users.FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&user); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": user})
}

// updateUserRequest is the payload for PUT /users/:id. Every field is
// optional (partial update) — name/avatar_url update the profile,
// current_password+password change the password. Email and provider are
// intentionally absent: this endpoint can never change them. Role can only
// be changed by an ADMIN caller (enforced in the handler, not by binding).
type updateUserRequest struct {
	Name            *string     `json:"name"`
	AvatarURL       *string     `json:"avatar_url"`
	CurrentPassword string      `json:"current_password"`
	Password        string      `json:"password"`
	Role            *model.Role `json:"role"`
}

// UpdateUser handles PUT /users/:id — lets a logged-in user edit their own
// name/avatar/password. An ADMIN caller may instead target any user's :id
// and additionally set role. A non-admin targeting someone else's :id (or
// trying to sneak a role change through on their own account) is rejected
// as a 403 — this is what keeps it from being an IDOR/privilege-escalation
// hole.
func (h *Handler) UpdateUser(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user id"})
		return
	}

	callerRole, _ := c.Get("role")
	isAdmin := callerRole == model.RoleAdmin

	if !isAdmin && c.GetString("user_id") != id.Hex() {
		c.JSON(http.StatusForbidden, gin.H{"error": "you can only edit your own account"})
		return
	}

	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Role != nil && !isAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "only admins can change role"})
		return
	}

	var user model.User
	if err := h.Users.FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&user); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	set := bson.M{}
	if req.Name != nil {
		set["name"] = *req.Name
	}
	if req.AvatarURL != nil {
		set["avatar_url"] = *req.AvatarURL
	}
	if req.Role != nil {
		if *req.Role != model.RoleUser && *req.Role != model.RoleAdmin {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid role"})
			return
		}
		set["role"] = *req.Role
	}

	if req.Password != "" {
		if user.Provider != "password" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "this account signs in via " + user.Provider + " and has no password to change"})
			return
		}
		if req.CurrentPassword == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "current_password is required to set a new password"})
			return
		}
		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.CurrentPassword)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "current password is incorrect"})
			return
		}
		if len(req.Password) < 8 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		set["password_hash"] = string(hash)
	}

	if len(set) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no fields to update"})
		return
	}

	if _, err := h.Users.UpdateOne(c.Request.Context(), bson.M{"_id": id}, bson.M{"$set": set}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if err := h.Users.FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": user})
}

// DeleteUser handles DELETE /users/:id — removes a user document by its ID.
func (h *Handler) DeleteUser(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user id"})
		return
	}

	result, err := h.Users.DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "user deleted successfully"})
}
