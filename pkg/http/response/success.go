package response

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// OK sends a 200 OK response with data.
// Google API style: success responses return the data object directly, without wrapping.
// Example:
//
//	{
//	  "id": 123,
//	  "username": "user",
//	  "email": "user@example.com"
//	}
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, data)
}

// Created sends a 201 Created response with data.
func Created(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, data)
}

// Accepted sends a 202 Accepted response with data.
func Accepted(c *gin.Context, data any) {
	c.JSON(http.StatusAccepted, data)
}

// NoContent sends a 204 No Content response.
func NoContent(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

// JSON sends a JSON response with the given status code and data.
func JSON(c *gin.Context, status int, data any) {
	c.JSON(status, data)
}
