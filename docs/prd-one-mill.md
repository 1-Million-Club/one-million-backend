1 Million Club - Product Requirements Document

Team Beta

1. Overview
   Problem Summary
   The 1 Million Club is a financial accountability community aiming to help members reach
   GHS 1 million by 2030 or 2035. Members invest independently using platforms of their
   choice, while the Club provides structure, motivation, and accountability.
   Currently, the Club relies on WhatsApp, manual onboarding, Google Forms,
   screenshots, and repeated follow-ups. While effective for small cohorts, this approach
   results in high admin effort, inefficiencies, poor visibility, and limited scalability as
   cohorts grow.
   Product Vision
   To create a lightweight, admin-first but member-empowering, secure digital platform that
   automates onboarding, member management, check-ins, reminders, reporting, and
   accountability—while maintaining the human warmth, trust, and motivational aspects of
   the community.
   The platform should reinforce positive financial behaviour, make consistency and
   progress visible, and scale beyond WhatsApp-based coordination without handling
   members’ money or sensitive financial data.
   Target Users/Personas
   ● Admin (Primary user, e.g., Desmond and support staff)
   ● Members (Investment club participants)
   ● Progress Stewards (Rotational role within subgroups)*
2. User Roles & Permissions
   2.1 Admin
- Primary user: Desmond and support staff
  Responsibilities:

● Manage cohorts and members
● Track investments and participation
● Send reminders and announcements
● Oversee accountability structures
● Identify inactive members quickly and follow up
Permissions:
● Full access to all member data (names, IDs, amounts)
● Create/manage subgroups and assign or rotate Progress Stewards
● View aggregate metrics and trends
● Export reports (CSV/Excel)
2.2 Member
- Investment club participant
  Responsibilities:
  ● Submit periodic investment check-ins
  ● Stay consistent with declared goals
  ● Engage with accountability structures
  Permissions:
  ● View only their own data
  ● Submit and edit their own check-ins
  ● View personal check-in history
  ● See personal progress indicators (consistency, totals)
  ● Access shared resources and learning materials
  ● Receive reminders and notifications
  Restrictions:
  ● Cannot view other members’ amounts or personal details
  ● Cannot access admin dashboards or analytics
  2.3 Progress Steward (Rotational Role)
- A subgroup member assigned to monitor activity
  Responsibilities:
  ● Encourage subgroup members
  ● Follow up on missed check-ins
  ● Relay announcements when required

Permissions:
● View subgroup status only (checked-in/not checked-in)
● No access to amounts, member details or admin dashboards

3. System Requirements & Feature List
   3.1 Onboarding & Membership Management
   Admin Features:
   ● Create cohorts
   ● Add members manually or via bulk upload
   ● Auto-generate unique Member IDs
   ● Assign members to cohorts
   ● Store basic member data: Name, Email, Cohort, Investment frequency,
   Investment amount band
   Constraints:
   ● No collection of bank details
   ● No storage of transaction proofs or screenshots*
   3.2 Member Check-In System
   Member Features:
   ● Secure login using email or Member ID
   ● Simple sign up/check-in form:
   ■ Select investment type (stocks, mutual funds, fixed deposit, etc.)
   ■ Enter investment amount
   ■ Select period (month/quarter)
   ● Confirmation after successful submission
   ● View personal submission history
   Rules:
   ● One to two check-ins per period (dependent on selected investment frequency)
   ● Admin can allow late submissions if needed
   3.3 Admin Dashboard & Reporting
   Admin Features:
   ● View member list and profiles

● See check-in status by: Month, Quarter, Year
● Identify inactive members in real time
● View aggregate metrics:
■ Total investments per month
■ Total investments per cohort
■ Year-to-date totals
● Export data (CSV/Excel)
3.4 Subgroups & Accountability
System Features:
● Automated creation of subgroups (~6 members each)
● Pair members based on Investment frequency and Investment amount band
● Assign Progress Stewards per subgroup
● Support rotation of steward role per defined period
Admin Controls:
● Manual override for subgroup assignments
● Ability to reassign members or stewards
3.5 Notifications & Reminders
Automated:
● Email reminders to members who miss a check-in
● Admin alerts for missed activity
Manual:
● Admin-triggered reminders
● Broadcast announcements
Notes:
● Email and in-app notifications supported
● WhatsApp is not replaced initially, but dependency is reduced
Optional (Future):
● SMS integration
3.6 Privacy & Data Visibility
Visibility Rules:

● Members: see only their own data
● Accountability partners*/stewards: See status only (checked-in/not checked-in)
● Admin: Full visibility (names, IDs, amounts)
Data Protection:
● No financial account information stored
● No screenshots or transaction proofs required*
● Minimal data collection to maintain trust
3.7 Member Progress Visibility
Member-Facing Features:
● View check-in history over time
● Consistency indicators (e.g., streaks, months completed)
● View total self-reported amount invested (personal only)
3.8 Resources & Learning Hub
Member Access:
● Webinar recordings
● Shared templates and materials
● Financial education resources
● “Money Fridays” or Q&A content archives
3.8 AI-Assisted Support (Exploratory / Phase-Next)
Capabilities:
● Embedded AI chat interface for members
● Used :
■ General financial questions
■ Clarifying concepts from shared resources
■ Guiding members to relevant materials

Constraints:
● Not personalised financial advice
● Not connected to personal investment data

4. Non-Functional Requirements
   ● Mobile-first design
   ● Simple, low-friction UI
   ● Secure authentication
   ● Scalable to multiple cohorts (100+ members each)
   ● Reliable email delivery
   ● Audit trail for submissions

5. Goals & Success Metrics
   5.1 Product Goals
   ● Reduce manual admin work related to onboarding, tracking, and reminders
   ● Improve visibility into member participation and consistency
   ● Help members clearly see their own progress over time
   ● Support accountability without exposing sensitive financial information
   ● Enable growth beyond WhatsApp-based coordination
   5.2 Key Success Metrics
   ● Admin can identify inactive members in under 1 minute
   ● Members complete a check-in in under 2 minutes
   ● Members can clearly see:
   ■ Their check-in history
   ■ Their consistency over time
   ■ Their total self-reported invested amount
   ● Reduction in manual reminders and screenshot submissions
   ● Improved month-over-month check-in consistency
5. Risks & Mitigation

Risk Mitigation

Members stop checking in Automated reminders and admin alerts

for inactivity

Privacy concerns reduce adoption Strict role-based visibility and minimal

data collection

Members do not adopt the platform. Simple, fast, mobile-friendly flows with

minimal data entry.

Accountability within subgroups weakens Automated inactivity detection and private

over time admin follow-up
Discomfort sharing financial information No screenshots or bank details collected;
only admin sees amounts, others see
check-in status only.