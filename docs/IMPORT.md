# Importing data

Settings > Data > Import brings records in from a CSV file or a zip of CSV files. You always see a preview first: it lists every problem by row, and nothing is saved until you confirm. Rows you already have are skipped, so importing the same file twice is safe, and each import can be undone.

## Where the data comes from

- **Fuelly** and **LubeLogger**: upload their CSV exports.
- **Drivestead template or export**: download the template on the import screen, fill in the files you need and upload one of them or the whole zip. The CSV exports from Drivestead import the same way.
- **Another CSV**: say what each file holds and match its columns. Likely matches are filled in for you.

## When the file doesn't say

Drivestead asks instead of guessing when a date could be read two ways (03/04/2026 is March 4 or April 3), when `1,234` could mean either of two numbers, and, for other CSVs, which volume and distance units the file uses.

In a template or export, a blank volume unit means your volume setting and distances are in the vehicle's odometer unit.

## Good to know

- Records can only go into vehicles you own. A `vehicles.csv` adds new ones.
- A row that names a vehicle Drivestead can't match is listed, and you choose where it goes.
- New service types and expense categories are added as needed.
- Attachments, documents, photos and repeating expense schedules are not part of CSV import. To move a whole installation, use a backup.
- Text starting with `=`, `+`, `-` or `@` is exported with an apostrophe in front, so a spreadsheet doesn't run it. Importing removes the apostrophe.
- Undoing an import keeps a vehicle it added if anything has been put on that vehicle since.

## Columns

Keep the header row. Rows starting with `EXAMPLE` are ignored.

<!-- columns: generated from internal/importer/template.go; a test fails if this differs -->

### Vehicles (`vehicles.csv`)

Vehicles to add. One you already have (same VIN, or same year, make, model and plate) is skipped.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `year` |  | Four digits. | `2019` |
| `make` | Yes | Up to 60 characters. | `Toyota` |
| `model` | Yes | Up to 60 characters. | `Pickup` |
| `trim` |  | Up to 60 characters. | `XL` |
| `vin` |  | Up to 17 characters. |  |
| `plate` |  | Up to 20 characters. | `ABC123` |
| `odometer_unit` |  | mi or km. Blank means your distance setting. | `mi` |
| `purchase_date` |  | A date, best as YYYY-MM-DD. | `2019-03-15` |
| `purchase_price` |  | A number without a currency sign, such as 45.20. | `28500.00` |
| `purchase_odometer` |  | Whole number, in the vehicle's odometer unit. | `12` |
| `archived` |  | yes or no (true and false work too). Blank means no. | `no` |
| `notes` |  | Free text. |  |

### Fill-ups (`fuel.csv`)

Each row needs an odometer or a trip distance, and at least two of volume, price per unit and total cost.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `date` | Yes | A date, best as YYYY-MM-DD, with an optional time (YYYY-MM-DD 17:30). | `2026-03-14` |
| `odometer` |  | Whole number, in the vehicle's odometer unit. | `42150` |
| `trip_distance` |  | Distance since the last fill-up. | `312.4` |
| `volume` | Yes | Amount of fuel. | `14.2` |
| `volume_unit` |  | gal_us, gal_uk or l. Blank means your volume setting, or what you choose on the import screen. | `gal_us` |
| `price_per_unit` |  | A number without a currency sign, such as 45.20. | `3.259` |
| `total_cost` |  | A number without a currency sign, such as 45.20. | `46.28` |
| `full` |  | yes or no (true and false work too). Blank means yes. | `yes` |
| `missed_previous` |  | yes or no (true and false work too). Blank means no. | `no` |
| `station` |  | Up to 120 characters. | `Main Street Fuel` |
| `fuel_grade` |  | Up to 60 characters. | `87` |
| `notes` |  | Free text. |  |
| `unusual_tank` |  | yes or no (true and false work too). Blank means no. Leaves the tank out of the fuel economy drop alert. | `no` |

### Service records (`services.csv`)

Maintenance and repairs.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `date` | Yes | A date, best as YYYY-MM-DD. | `2026-02-01` |
| `type` | Yes | Up to 80 characters. New types are added. | `Oil & filter change` |
| `odometer` |  | Whole number, in the vehicle's odometer unit. | `41200` |
| `performed_by` |  | diy or shop. Blank means what you choose on the import screen. | `shop` |
| `shop` |  | Up to 120 characters. | `Corner Garage` |
| `cost` |  | A number without a currency sign, such as 45.20. | `89.95` |
| `parts` |  | Parts separated by semicolons, each like 2x Name (Brand) #PartNumber. | `Oil filter (Acme) #OF-1` |
| `notes` |  | Free text. |  |
| `repair` |  | yes or no (true and false work too). Blank means no, which is maintenance. | `no` |

### Upgrades (`upgrades.csv`)

Upgrades and modifications.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `category` |  | Up to 60 characters. Blank means Imported. | `Accessories` |
| `name` | Yes | Up to 120 characters. | `Bed liner` |
| `brand` |  | Up to 80 characters. | `Acme` |
| `part_number` |  | Up to 80 characters. | `BL-200` |
| `cost` |  | A number without a currency sign, such as 45.20. | `199.00` |
| `status` |  | planned, installed or removed. Blank means installed. | `installed` |
| `install_date` |  | A date, best as YYYY-MM-DD. | `2025-11-20` |
| `install_odometer` |  | Whole number, in the vehicle's odometer unit. | `38900` |
| `removed_date` |  | A date, best as YYYY-MM-DD. |  |
| `removed_odometer` |  | Whole number, in the vehicle's odometer unit. |  |
| `notes` |  | Free text. |  |

### Other expenses (`expenses.csv`)

Insurance, registration, tolls and other costs. Repeating costs come in as single entries.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `date` | Yes | A date, best as YYYY-MM-DD. | `2026-01-05` |
| `category` | Yes | Up to 80 characters. New categories are added, private to you. | `Insurance` |
| `amount` | Yes | A number without a currency sign, such as 45.20. | `612.00` |
| `odometer` |  | Whole number, in the vehicle's odometer unit. |  |
| `vendor` |  | Up to 120 characters. | `Sample Mutual` |
| `notes` |  | Free text. |  |

### Scheduled services (`scheduled_services.csv`)

Services that come due by mileage, date or both.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `title` | Yes | Up to 120 characters. | `Tire rotation` |
| `due_mode` |  | distance, date or either. Blank means worked out from the two columns below. | `either` |
| `due_odometer` |  | Whole number, in the vehicle's odometer unit. | `47000` |
| `due_date` |  | A date, best as YYYY-MM-DD. | `2026-09-01` |
| `interval_distance` |  | Whole number, in the vehicle's odometer unit. | `5000` |
| `interval_months` |  | 1 to 240. | `6` |
| `completed` |  | yes or no (true and false work too). Blank means no. | `no` |
| `notes` |  | Free text. |  |

### Warranties (`warranties.csv`)

Warranties on a whole vehicle. Add a warranty on a single service or upgrade from that record.

| Column | Required | Accepted | Example |
|---|---|---|---|
| `vehicle` |  | Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. Blank means the vehicle you choose on the import screen. | `2019 Sample Pickup` |
| `name` | Yes | Up to 120 characters. | `Powertrain` |
| `covers` |  | Blank or Whole vehicle. Other values are skipped. | `Whole vehicle` |
| `end_date` |  | A date, best as YYYY-MM-DD. A warranty needs an end date, an end mileage or both. | `2029-03-15` |
| `end_odometer` |  | Whole number, in the vehicle's odometer unit. | `60000` |
| `notes` |  | Free text. |  |

