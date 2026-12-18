export const queryKeys = {
  me: ["me"] as const,
  semesters: ["semesters"] as const,
  offerings: (semesterId: number, q: string, page: number, pageSize: number) =>
    ["offerings", semesterId, q, page, pageSize] as const,
  offeringsBySemester: (semesterId: number) => ["offerings", semesterId] as const,
  sections: (offeringId: number) => ["sections", offeringId] as const,
  enrollmentDetails: (semesterId: number) => ["enrollments", "details", semesterId] as const,
};
