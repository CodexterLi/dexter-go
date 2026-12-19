// Package response provides HTTP response helpers following Google API Design Guide.
//
// Response Format:
//
// Success Response (returns the data object directly):
//
//	{
//	  "id": 123,
//	  "username": "user",
//	  "email": "user@example.com"
//	}
//
// Error Response (wrapped in an "error" field):
//
//	{
//	  "error": {
//	    "code": 400,
//	    "message": "Invalid request",
//	    "status": "Bad Request",
//	    "details": "..."
//	  }
//	}
//
// Reference: https://cloud.google.com/apis/design/errors
package response
