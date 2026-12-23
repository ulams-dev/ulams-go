package tenancy

import (
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/compat"
)

// The platform operations API's read endpoints, the Go counterparts of
// Ulams\Tenancy\Http\Controllers\PlatformOperationController's index and
// show methods. The handlers answer the sendResponse envelope
// ({"success": true, "message": ..., "data": ...}) through compat, with the
// messages the PHP __() calls carry ("Tenant operations", "Tenant operation";
// no language file holds those keys, so PHP answers the keys themselves).
//
// The operation JSON is the TenantOperationResource's shape, which
// newOperationResponse (handlers_platform.go) already builds for the write
// endpoints' 202 bodies.

// OperationsIndex lists the fifty newest tenant operations, the PHP
// PlatformOperationController::index (latest('created_at')->limit(50)). The
// collection is not paginated: the PHP answers the whole collection under the
// sendResponse envelope.
func OperationsIndex(r *web.Request) *web.Response {
	operations, err := model.Query[TenantOperation]().
		OrderByDesc("created_at").
		Limit(50).
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	responses := make([]operationResponse, 0, len(operations))
	for _, operation := range operations {
		responses = append(responses, newOperationResponse(operation))
	}

	return compat.OK(responses, compat.T(r, "Tenant operations", nil))
}

// OperationsShow answers one operation, the PHP
// PlatformOperationController::show. The route constrains the id to
// [0-9a-z]{26}, so an id outside the pattern never reaches the handler (the
// PHP route's where() does the same, and the controller's preg_match is the
// redundant second gate). An unknown id answers the 404 the PHP
// NotFoundHttpException('Operation not found.') renders.
func OperationsShow(r *web.Request) *web.Response {
	operation, err := model.Find[TenantOperation](r, r.PathValue("id"))
	if err != nil {
		if db.IsNotFound(err) {
			return compat.Error(http.StatusNotFound, "Operation not found.", nil)
		}

		return web.Fail(err)
	}

	return compat.OK(newOperationResponse(operation), compat.T(r, "Tenant operation", nil))
}