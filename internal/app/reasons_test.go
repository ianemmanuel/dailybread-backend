package app

import (
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

const reasonsA = "/api/admin/v1/action-reasons"

func offeredReasons(rows []obj) string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r["code"].(string)+"="+r["label"].(string))
	}
	return strings.Join(out, ",")
}

// The library: who may write what, a country's own version, and what is offered.
func TestReasonLibrary(t *testing.T) {
	m := newMenu(t)
	m.exec(`DELETE FROM "AdminActionReason"`)
	keys := []iam.PermissionKey{iam.PermSettingsActionReasonsWrite, iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate, iam.PermMerchantsApplicationsReview}
	global, here, there := m.admin("", keys...), m.admin(m.country, keys...), m.admin(m.elsewhere, keys...)
	market, reader := m.market(true, keys...), m.admin(m.country, iam.PermMerchantsMealsRead)
	body := func(label string, more obj) obj {
		return with(obj{"label": label, "description": "Please put " + label + " right.", "appliesTo": []string{"menu_item.sent_back"}}, more)
	}

	// Platform reasons are a global admin's; a code is made from the name, once.
	m.want(m.call(here, "POST", reasonsA, body("Wrong photo", nil)), 403, "REASON_SCOPE_FORBIDDEN")
	m.want(m.call(reader, "POST", reasonsA, body("Wrong photo", nil)), 403, "FORBIDDEN")
	var photo obj
	m.logged(func() { photo = m.ok(global, "POST", reasonsA, body("Wrong photo", nil)) }, "admin_action_reason.created")
	if photo["code"] != "WRONG_PHOTO" || photo["countryId"] != nil || photo["canManage"] != true {
		t.Fatalf("%v", photo)
	}
	if again := m.ok(global, "POST", reasonsA, body("Wrong photo", nil)); again["code"] != "WRONG_PHOTO_2" {
		t.Fatalf("%v", again)
	}
	if o := m.ok(global, "POST", reasonsA, body("Other", nil)); o["code"] != "OTHER_2" {
		t.Fatalf("the reserved code was given out: %v", o)
	}
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"code": "OTHER"})), 400, "RESERVED_REASON_CODE")
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"code": "MINE"})), 400, "CODE_IS_SYSTEM_GENERATED")
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"countryId": "nowhere"})), 404, "COUNTRY_NOT_FOUND")
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"description": " "})), 400, "VALIDATION_ERROR")
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"appliesTo": []string{}})), 400, "VALIDATION_ERROR")
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"appliesTo": []string{"customer.refund"}})), 400, "UNKNOWN_REASON_ACTION")
	// Whoever writes the words must be allowed to do what they justify.
	m.want(m.call(global, "POST", reasonsA, body("X", obj{"appliesTo": []string{"menu_item.banned"}})), 403, "REASON_ACTION_FORBIDDEN")

	// A country's version shares the code, and is seen by nobody from elsewhere.
	m.want(m.call(there, "POST", reasonsA, body("Theirs", obj{"countryId": m.country})), 404, "COUNTRY_NOT_FOUND")
	m.want(m.call(market, "POST", reasonsA, body("Theirs", obj{"countryId": m.country})), 403, "REASON_SCOPE_FORBIDDEN")
	mine := m.ok(here, "POST", reasonsA, body("Photo of something else", obj{"countryId": m.country, "code": "WRONG_PHOTO"}))
	if mine["replacesPlatformId"] != photo["id"] || mine["platform"].(obj)["label"] != "Wrong photo" {
		t.Fatalf("%v", mine)
	}
	m.want(m.call(here, "POST", reasonsA, body("Twice", obj{"countryId": m.country, "code": "WRONG_PHOTO"})), 409, "DUPLICATE_REASON")
	m.want(m.call(there, "GET", reasonsA+"/"+id(mine), nil), 404, "NOT_FOUND")
	m.want(m.call(there, "PATCH", reasonsA+"/"+id(mine), obj{"label": "x", "expectedUpdatedAt": mine["updatedAt"]}), 404, "NOT_FOUND")
	m.want(m.call(there, "GET", reasonsA+"?countryId="+m.country, nil), 404, "COUNTRY_NOT_FOUND")
	if got := offeredReasons(list(m.ok(there, "GET", reasonsA, nil), "reasons")); got != "OTHER_2=Other,WRONG_PHOTO=Wrong photo,WRONG_PHOTO_2=Wrong photo" {
		t.Fatal(got)
	}

	// What is offered is what would be taken: the country's own words, never another's.
	pick := reasonsA + "/choices?action=menu_item.sent_back&countryId="
	if got := offeredReasons(list(m.ok(here, "GET", pick+m.country, nil), "reasons")); got != "OTHER_2=Other,WRONG_PHOTO=Photo of something else,WRONG_PHOTO_2=Wrong photo" {
		t.Fatal(got)
	}
	if got := offeredReasons(list(m.ok(there, "GET", pick+m.elsewhere, nil), "reasons")); !strings.Contains(got, "WRONG_PHOTO=Wrong photo") {
		t.Fatal(got)
	}
	m.want(m.call(there, "GET", pick+m.country, nil), 404, "COUNTRY_NOT_FOUND")
	m.want(m.call(global, "GET", pick, nil), 400, "COUNTRY_REQUIRED")
	m.want(m.call(here, "GET", reasonsA+"/choices?action=customer.refund&countryId="+m.country, nil), 400, "INVALID_ACTION")
	m.want(m.call(here, "GET", reasonsA+"/choices?action=menu_item.banned&countryId="+m.country, nil), 403, "FORBIDDEN")
	if p := m.ok(market, "GET", pick+m.country, nil); p["canUseOther"] != false || p["canEscalate"] != true || p["canAddWords"] != false {
		t.Fatalf("%v", p)
	}
	if p := m.ok(here, "GET", reasonsA+"/choices?action=merchant_application.needs_revision&countryId="+m.country, nil); p["canUseOther"] != true || p["canAddWords"] != true {
		t.Fatalf("%v", p)
	}

	// Two admins with the same page open: the second is told.
	path := reasonsA + "/" + id(photo)
	m.want(m.call(global, "PATCH", path, obj{"label": "x"}), 400, "MISSING_FIELDS")
	m.want(m.call(here, "PATCH", path, obj{"label": "x", "expectedUpdatedAt": photo["updatedAt"]}), 403, "REASON_SCOPE_FORBIDDEN")
	var next obj
	m.logged(func() {
		next = m.ok(global, "PATCH", path, obj{"label": "Photo is wrong", "expectedUpdatedAt": photo["updatedAt"]})
	}, "admin_action_reason.updated")
	if next["code"] != "WRONG_PHOTO" || next["label"] != "Photo is wrong" {
		t.Fatalf("a rename moved the code: %v", next)
	}
	m.want(m.call(global, "PATCH", path, obj{"label": "Mine", "expectedUpdatedAt": photo["updatedAt"]}), 409, "REASON_CHANGED")
	m.logged(func() {
		m.ok(global, "PATCH", path, obj{"label": "Photo is wrong", "expectedUpdatedAt": next["updatedAt"]})
	})

	// Uses that take no reason today are kept, and still guard the words.
	m.exec(`UPDATE "AdminActionReason" SET "appliesTo" = ARRAY['menu_item.sent_back','merchant_account.suspended'] WHERE "id"=$1`, id(photo))
	m.want(m.call(global, "PATCH", path, obj{"label": "Mine", "expectedUpdatedAt": next["updatedAt"]}), 403, "REASON_ACTION_FORBIDDEN")
	both := m.admin("", append(keys, iam.PermMerchantsAccountsSuspend)...)
	m.ok(both, "PATCH", path, obj{"appliesTo": []string{"meal.hidden"}, "expectedUpdatedAt": next["updatedAt"]})
	if got := m.one(`SELECT array_to_string("appliesTo", ',') FROM "AdminActionReason" WHERE "id"=$1`, id(photo)); got != "meal.hidden,merchant_account.suspended" {
		t.Fatal(got)
	}
	m.want(m.call(global, "DELETE", path, nil), 404, "NOT_FOUND") // no such route: one is switched off
}

// One rule, whoever asks: an application is refused by the same reasons as a dish.
func TestOneReasonRule(t *testing.T) {
	m := newMenu(t)
	global := m.admin("", iam.PermMerchantsMealsModerate, iam.PermMerchantsMealsRead)
	item := m.item("ZZ Pilau", 500)
	back := func(w who, code, words string) res {
		return m.call(w, "POST", catA+"/items/"+id(item)+"/send-back", obj{"reasonCode": code, "merchantMessage": words, "expectedUpdatedAt": item["updatedAt"]})
	}
	m.want(back(global, "", ""), 400, "REASON_REQUIRED")
	m.want(back(global, "OTHER", "too short"), 400, "OTHER_NEEDS_EXPLANATION")
	m.want(back(global, "ZZ_DISH_SEND_BACK", "and my own words"), 400, "MERCHANT_MESSAGE_ONLY_FOR_OTHER")
	m.want(back(global, "ZZ_DISH_BAN", ""), 400, "REASON_NOT_APPLICABLE")
	m.want(back(global, "NOPE", ""), 400, "INVALID_REASON_CODE")
	// Another country's reason does not exist here.
	m.exec(`INSERT INTO "AdminActionReason" ("code","label","description","appliesTo","countryId") VALUES ('ZZ_ABROAD','ZZ','Words.',ARRAY['menu_item.sent_back'],$1)`, m.elsewhere)
	m.want(back(global, "ZZ_ABROAD", ""), 400, "INVALID_REASON_CODE")
	m.want(back(global, "ZZ_DISH_SEND_BACK", ""), 200, "")

	// What was decided keeps its words, whatever becomes of the reason.
	m.exec(`UPDATE "AdminActionReason" SET "label"='New', "description"='New words', "isActive"=false WHERE "code"='ZZ_DISH_SEND_BACK'`)
	if got := m.one(`SELECT "metadata"->'reason'->>'merchantMessage' FROM "AuditLog" WHERE "action"='menu_item.sent_back' AND "entityId"=$1`, id(item)); got != "Please change this: DISH_SEND_BACK" {
		t.Fatal(got)
	}
}
