package router

import (
	"fmt"
	"log/slog"
	"net/http"

	"course-registration-system/internal/admin"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

// Deps groups the dependencies required to construct the API router.
type Deps struct {
	Logger              *slog.Logger
	LoginRateLimitRPS   float64
	LoginRateLimitBurst int
	TrustedProxyCIDRs   []string
	Health              *handler.HealthHandler
	IAM                 *handler.IAMHandler
	Admin               *admin.Handler
	Scheduling          *handler.SchedulingHandler
	Registration        *handler.RegistrationHandler
}

// New constructs the Gin engine with observability, security limits, healthchecks, and /api/v1 routes.
func New(deps Deps) *gin.Engine {
	r, err := NewWithError(deps)
	if err != nil {
		panic(err)
	}
	return r
}

// NewWithError constructs the Gin engine and returns an error if trusted proxy configuration is invalid.
func NewWithError(deps Deps) (*gin.Engine, error) {
	r := gin.New()
	r.Use(middleware.RequestID(), middleware.Logger(deps.Logger), middleware.Recovery())

	// Trust only explicitly configured internal proxies; nil trusts only the direct peer.
	var proxies []string
	if len(deps.TrustedProxyCIDRs) > 0 {
		proxies = deps.TrustedProxyCIDRs
	}
	if err := r.SetTrustedProxies(proxies); err != nil {
		return nil, fmt.Errorf("configure trusted proxies: %w", err)
	}
	r.HandleMethodNotAllowed = true

	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, httpx.ErrorResponse{
			Code:  "route_not_found",
			Error: "route not found",
		})
	})
	r.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, httpx.ErrorResponse{
			Code:  "method_not_allowed",
			Error: "method not allowed",
		})
	})

	healthHandler := deps.Health
	if healthHandler == nil {
		healthHandler = handler.NewHealthHandler()
	}
	r.GET("/health", healthHandler.Health)

	api := r.Group("/api/v1")
	api.GET("/health", healthHandler.Health)
	api.Use(middleware.MaxBodySize(httpx.MaxJSONBodyBytes))

	api.POST("/login", middleware.LoginRateLimit(deps.LoginRateLimitRPS, deps.LoginRateLimitBurst), deps.IAM.Login)

	authed := api.Group("", middleware.BearerAuth())
	authed.POST("/logout", deps.IAM.Logout)
	authed.GET("/me", deps.IAM.Me)
	admin.RegisterRoutes(authed, deps.Admin)
	authed.GET("/semesters", deps.Scheduling.ListSemesters)
	authed.GET("/semesters/:id/offerings", deps.Scheduling.ListSemesterOfferings)
	authed.GET("/offerings/:id/sections", deps.Scheduling.ListOfferingSections)
	authed.POST("/registrations", deps.Registration.RequestSection)
	authed.POST("/registrations/cancel", deps.Registration.CancelEnrollment)
	authed.GET("/registrations/requests/:requestId", deps.Registration.GetRegistrationRequestStatus)
	authed.GET("/enrollments", deps.Registration.ListMyEnrollments)
	authed.GET("/enrollments/details", deps.Registration.ListMyEnrollmentDetails)
	authed.GET("/registrar/underfilled-sections", deps.Registration.ListUnderfilledSections)
	authed.GET("/registrar/corequisite-reviews", deps.Registration.ListCorequisiteReviews)
	authed.POST("/registrar/cancel-section", deps.Registration.CancelUnderfilledSection)

	return r, nil
}
