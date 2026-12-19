export interface ErrorResponse {
  code: string;
  error: string;
}

export interface ReceiptResponse {
  turn_no: number;
  accepted: boolean;
  result_code: string;
  detail: string;
  enrollment_id: number | null;
  policy_code: string | null;
}

export interface LoginRequest {
  username: string;
  password: string;
}

export interface AuthStatusResponse {
  authenticated: boolean;
  expires_at: string;
}

export interface MeResponse {
  user_id: number;
  username: string;
  student_id: number | null;
  student_code: string | null;
  full_name: string | null;
  major_code: string | null;
  major_name: string | null;
  roles: string[];
  permissions: string[];
}

export interface SemesterPeriod {
  period_id: number;
  phase: "official" | "supplementary" | "adjustment";
  opens_at: string;
  closes_at: string;
  can_register: boolean;
  can_switch: boolean;
  can_cancel: boolean;
}

export interface SemesterItem {
  semester_id: number;
  code: string;
  default_max_credits: number;
  min_credits: number;
  academic_year_start: number;
  term_no: number;
  term_type: string;
  week1_monday: string;
  teaching_weeks: number;
  effective_credit_limit: number;
  active_period: SemesterPeriod | null;
  periods: SemesterPeriod[];
}

export interface SemestersResponse {
  items: SemesterItem[];
}

export interface OfferingItem {
  offering_id: number;
  semester_id: number;
  course_id: number;
  course_code: string;
  course_name: string;
  credits: number;
  is_common: boolean;
  section_count: number;
  available_seats: number;
}

export interface OfferingsResponse {
  items: OfferingItem[];
  page: number;
  page_size: number;
  total: number;
}

export interface SectionAvailabilityItem {
  offering_id: number;
  section_id: number;
  section_code: string;
  lab_id: number | null;
  lab_code: string | null;
  section_capacity: number;
  lab_capacity: number | null;
  section_enrollment: number;
  lab_enrollment: number | null;
  section_remaining: number;
  lab_remaining: number | null;
  available_seats: number;
}

export interface SectionsResponse {
  items: SectionAvailabilityItem[];
}

export interface EnrollmentItem {
  enrollment_id: number;
  section_id: number;
  lab_id: number | null;
  credits: number;
  status: string;
}

export interface EnrollmentsResponse {
  items: EnrollmentItem[];
}

export interface EnrollmentDetailItem {
  enrollment_id: number;
  offering_id: number;
  course_id: number;
  course_code: string;
  course_name: string;
  section_id: number;
  section_code: string;
  lab_id: number | null;
  lab_code: string | null;
  credits: number;
  status: string;
}

export interface EnrollmentDetailsResponse {
  items: EnrollmentDetailItem[];
}

export interface RegistrationRequest {
  section_id: number;
  lab_id?: number | null;
  existing_id?: number | null;
  request_id?: string;
}

export interface CancelRegistrationRequest {
  enrollment_id: number;
  request_id?: string;
}

export interface RegistrationRequestStatusResponse {
  request_id: string;
  found: boolean;
  operation?: "register" | "cancel";
  status?: "completed" | "rejected";
  http_status?: number;
  receipt?: ReceiptResponse;
  error?: ErrorResponse;
}
